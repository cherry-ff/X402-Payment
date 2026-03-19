import base64
import json
import unittest
from urllib import error as urllib_error

from buyer.approval import StaticApprover
from buyer.signer import DemoSigner
from buyer.state import MemoryOperationStore, PaymentOperation, STATUS_RESULT_PENDING, STATUS_RESULT_READY, encode_body
from buyer.skill import (
    HEADER_PAYMENT_REQUIRED,
    HEADER_PAYMENT_RESPONSE,
    HEADER_PAYMENT_SIGNATURE,
    InvocationResult,
    PaymentApprovalDeclined,
    PaymentResultUnavailable,
    PaymentRetryRequired,
    PaymentSkill,
    build_result_url,
    compute_recovery_key,
    compute_request_digest,
)


def encode_payment_required() -> str:
    payload = {
        "x402Version": 2,
        "resource": {
            "url": "/relay/providers/weather/v1/current",
            "description": "weather.v1.current",
        },
        "accepts": [
            {
                "scheme": "exact",
                "network": "eip155:84532",
                "asset": "0x036CbD53842c5426634e7929541eC2318f3dCF7e",
                "amount": "1000",
                "payTo": "0x1111111111111111111111111111111111111111",
                "maxTimeoutSeconds": 300,
            }
        ],
        "extensions": {
            "payment-identifier": {
                "info": {"required": True}
            }
        },
    }
    return base64.b64encode(json.dumps(payload).encode("utf-8")).decode("utf-8")


class SenderRecorder:
    def __init__(self, responses):
        self.responses = list(responses)
        self.calls = []

    def __call__(self, method, url, headers, body):
        next_item = self.responses.pop(0)
        self.calls.append(
            {
                "method": method,
                "url": url,
                "headers": dict(headers),
                "body": body,
            }
        )
        if isinstance(next_item, Exception):
            raise next_item
        return next_item


class PaymentSkillTests(unittest.TestCase):
    def test_invoke_returns_direct_response_without_payment(self):
        sender = SenderRecorder(
            [
                InvocationResult(
                    status=200,
                    headers={"Content-Type": "application/json"},
                    body='{"ok": true}',
                )
            ]
        )
        skill = PaymentSkill(sender=sender)

        result = skill.invoke("GET", "http://example.com/resource")

        self.assertEqual(200, result.status)
        self.assertEqual(1, len(sender.calls))

    def test_invoke_retries_after_402_with_payment_signature(self):
        sender = SenderRecorder(
            [
                InvocationResult(
                    status=402,
                    headers={HEADER_PAYMENT_REQUIRED: encode_payment_required()},
                    body="payment required",
                ),
                InvocationResult(
                    status=200,
                    headers={"Content-Type": "application/json"},
                    body='{"ok": true}',
                ),
            ]
        )
        skill = PaymentSkill(
            approver=StaticApprover(True),
            signer=DemoSigner(),
            sender=sender,
        )

        result = skill.invoke("GET", "http://example.com/resource")

        self.assertEqual(200, result.status)
        self.assertEqual(2, len(sender.calls))
        self.assertIn(HEADER_PAYMENT_SIGNATURE, sender.calls[1]["headers"])
        decoded = base64.b64decode(sender.calls[1]["headers"][HEADER_PAYMENT_SIGNATURE]).decode("utf-8")
        payload = json.loads(decoded)
        self.assertEqual("exact", payload["accepted"]["scheme"])
        self.assertTrue(payload["extensions"]["payment-identifier"]["info"]["id"].startswith("pay_demo_"))

    def test_invoke_raises_when_user_declines_payment(self):
        sender = SenderRecorder(
            [
                InvocationResult(
                    status=402,
                    headers={HEADER_PAYMENT_REQUIRED: encode_payment_required()},
                    body="payment required",
                )
            ]
        )
        skill = PaymentSkill(
            approver=StaticApprover(False, "user declined"),
            signer=DemoSigner(),
            sender=sender,
        )

        with self.assertRaises(PaymentApprovalDeclined):
            skill.invoke("GET", "http://example.com/resource")

        self.assertEqual(1, len(sender.calls))

    def test_invoke_raises_when_retry_still_requires_payment(self):
        sender = SenderRecorder(
            [
                InvocationResult(
                    status=402,
                    headers={HEADER_PAYMENT_REQUIRED: encode_payment_required()},
                    body="payment required",
                ),
                InvocationResult(
                    status=402,
                    headers={HEADER_PAYMENT_REQUIRED: encode_payment_required()},
                    body="payment still required",
                ),
            ]
        )
        skill = PaymentSkill(
            approver=StaticApprover(True),
            signer=DemoSigner(),
            sender=sender,
        )

        with self.assertRaises(PaymentRetryRequired):
            skill.invoke("GET", "http://example.com/resource")

        self.assertEqual(2, len(sender.calls))

    def test_invoke_recovers_result_after_signed_request_transport_failure(self):
        body = b'{"city":"shanghai"}'
        initial_url = "http://example.com/relay/providers/weather/v1/current?units=metric"
        request_digest = compute_request_digest("POST", initial_url, body)
        result_url = build_result_url(initial_url, "pay_demo_recover", request_digest)

        class RecoveringSigner(DemoSigner):
            def create_payment_payload(self, payment_id, payment_required):
                return super().create_payment_payload("pay_demo_recover", payment_required)

        sender = SenderRecorder(
            [
                InvocationResult(
                    status=402,
                    headers={HEADER_PAYMENT_REQUIRED: encode_payment_required()},
                    body="payment required",
                ),
                urllib_error.URLError("connection reset by peer"),
                InvocationResult(
                    status=202,
                    headers={"Content-Type": "application/json"},
                    body='{"payment_id":"pay_demo_recover","settlement_status":"pending"}',
                ),
                InvocationResult(
                    status=200,
                    headers={"Content-Type": "application/json", HEADER_PAYMENT_RESPONSE: "abc"},
                    body='{"ok": true, "recovered": true}',
                ),
            ]
        )
        skill = PaymentSkill(
            approver=StaticApprover(True),
            signer=RecoveringSigner(),
            sender=sender,
            recovery_delays=(0.0,),
        )

        result = skill.invoke("POST", initial_url, body=body)

        self.assertEqual(200, result.status)
        self.assertEqual(result_url, sender.calls[2]["url"])
        self.assertEqual(result_url, sender.calls[3]["url"])
        self.assertEqual("GET", sender.calls[2]["method"])
        self.assertEqual(
            compute_recovery_key(sender.calls[1]["headers"][HEADER_PAYMENT_SIGNATURE]),
            sender.calls[2]["headers"]["X-X402-Recovery-Key"],
        )

    def test_invoke_raises_when_recovery_result_is_unavailable(self):
        sender = SenderRecorder(
            [
                InvocationResult(
                    status=402,
                    headers={HEADER_PAYMENT_REQUIRED: encode_payment_required()},
                    body="payment required",
                ),
                InvocationResult(
                    status=503,
                    headers={HEADER_PAYMENT_RESPONSE: "abc"},
                    body='{"error":{"code":"settlement_unknown","detail":"still reconciling"}}',
                ),
                InvocationResult(
                    status=503,
                    headers={"Content-Type": "application/json"},
                    body='{"payment_id":"pay_demo_unavailable","settlement_status":"unknown","error_detail":"still reconciling"}',
                ),
            ]
        )

        class FixedPaymentIDSigner(DemoSigner):
            def create_payment_payload(self, payment_id, payment_required):
                return super().create_payment_payload("pay_demo_unavailable", payment_required)

        skill = PaymentSkill(
            approver=StaticApprover(True),
            signer=FixedPaymentIDSigner(),
            sender=sender,
            recovery_delays=(),
        )

        with self.assertRaises(PaymentResultUnavailable):
            skill.invoke("GET", "http://example.com/relay/providers/weather/v1/current")

    def test_invoke_retries_same_signed_request_after_recovery_miss(self):
        sender = SenderRecorder(
            [
                InvocationResult(
                    status=402,
                    headers={HEADER_PAYMENT_REQUIRED: encode_payment_required()},
                    body="payment required",
                ),
                InvocationResult(
                    status=503,
                    headers={HEADER_PAYMENT_RESPONSE: "abc"},
                    body='{"error":{"code":"provider_result_unavailable","detail":"temporary"}}',
                ),
                InvocationResult(
                    status=503,
                    headers={"Content-Type": "application/json"},
                    body='{"error":{"code":"payment_result_unavailable","detail":"result missing"}}',
                ),
                InvocationResult(
                    status=200,
                    headers={"Content-Type": "application/json"},
                    body='{"ok": true, "replayed_request": true}',
                ),
            ]
        )

        skill = PaymentSkill(
            approver=StaticApprover(True),
            signer=DemoSigner(),
            sender=sender,
            recovery_delays=(),
        )

        result = skill.invoke("POST", "http://example.com/relay/providers/checkout/v1/charge", body=b'{"sku":"book_1"}')

        self.assertEqual(200, result.status)
        self.assertEqual(4, len(sender.calls))
        self.assertEqual("POST", sender.calls[3]["method"])
        self.assertIn(HEADER_PAYMENT_SIGNATURE, sender.calls[3]["headers"])

    def test_invoke_persists_operation_state(self):
        sender = SenderRecorder(
            [
                InvocationResult(
                    status=402,
                    headers={HEADER_PAYMENT_REQUIRED: encode_payment_required()},
                    body="payment required",
                ),
                InvocationResult(
                    status=200,
                    headers={"Content-Type": "application/json"},
                    body='{"ok": true}',
                ),
            ]
        )
        store = MemoryOperationStore()

        class FixedPaymentIDSigner(DemoSigner):
            def create_payment_payload(self, payment_id, payment_required):
                return super().create_payment_payload("pay_demo_stateful", payment_required)

        skill = PaymentSkill(
            approver=StaticApprover(True),
            signer=FixedPaymentIDSigner(),
            sender=sender,
            operation_store=store,
        )

        result = skill.invoke("GET", "http://example.com/relay/providers/weather/v1/current")

        self.assertTrue(result.operation_id.startswith("op_demo_"))
        self.assertEqual("pay_demo_stateful", result.payment_id)
        stored = store.load(result.operation_id)
        self.assertEqual(STATUS_RESULT_READY, stored.status)
        self.assertEqual("pay_demo_stateful", stored.payment_id)
        self.assertIsNotNone(stored.result)
        self.assertEqual(200, stored.result.status)

    def test_recover_operation_uses_persisted_signed_request_context(self):
        body = b'{"order_id":"ord_1","amount":"1000"}'
        url = "http://example.com/relay/providers/checkout/v1/charge"
        request_digest = compute_request_digest("POST", url, body)
        result_url = build_result_url(url, "pay_demo_restore", request_digest)

        sender = SenderRecorder(
            [
                InvocationResult(
                    status=202,
                    headers={"Content-Type": "application/json"},
                    body='{"payment_id":"pay_demo_restore","settlement_status":"pending"}',
                ),
                InvocationResult(
                    status=200,
                    headers={"Content-Type": "application/json"},
                    body='{"ok": true, "restored": true}',
                ),
            ]
        )
        store = MemoryOperationStore()
        store.save(
            PaymentOperation(
                operation_id="op_demo_restore",
                status=STATUS_RESULT_PENDING,
                method="POST",
                url=url,
                headers={},
                body_b64=encode_body(body),
                payment_id="pay_demo_restore",
                request_digest=request_digest,
                signed_headers={HEADER_PAYMENT_SIGNATURE: "signed-payload"},
                created_at="1",
                updated_at="1",
            )
        )

        skill = PaymentSkill(
            approver=StaticApprover(True),
            signer=DemoSigner(),
            sender=sender,
            operation_store=store,
            recovery_delays=(0.0,),
        )

        result = skill.recover_operation("op_demo_restore")

        self.assertEqual(200, result.status)
        self.assertEqual("op_demo_restore", result.operation_id)
        self.assertEqual("pay_demo_restore", result.payment_id)
        self.assertEqual(result_url, sender.calls[0]["url"])
        self.assertEqual(
            compute_recovery_key("signed-payload"),
            sender.calls[0]["headers"]["X-X402-Recovery-Key"],
        )
        stored = store.load("op_demo_restore")
        self.assertEqual(STATUS_RESULT_READY, stored.status)
        self.assertIsNotNone(stored.result)
        self.assertEqual('{"ok": true, "restored": true}', stored.result.body)

    def test_compute_request_digest_preserves_encoded_query_string(self):
        digest = compute_request_digest(
            "POST",
            "http://example.com/relay/providers/weather/v1/current?city=shanghai&units=metric%2Fsi",
            b'{"city":"shanghai"}',
        )

        self.assertEqual(
            "e60730bfa47887eb54573ae01c75bf3a02fd5b36f452d5fb923041b7a6585f99",
            digest,
        )
