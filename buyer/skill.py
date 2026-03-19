import base64
import hashlib
import json
import time
from collections.abc import Callable
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any
from urllib import error as urllib_error
from urllib import parse as urllib_parse
from urllib import request as urllib_request

from .approval import Approver, CLIApprover
from .signer import Signer, generate_payment_id
from .state import (
    STATUS_APPROVAL_DECLINED,
    STATUS_AWAITING_USER_APPROVAL,
    STATUS_FAILED,
    STATUS_PAYMENT_SUBMITTED,
    STATUS_RESULT_PENDING,
    STATUS_RESULT_READY,
    STATUS_RESULT_UNAVAILABLE,
    STATUS_RETRY_REQUIRED,
    FileOperationStore,
    OperationNotFoundError,
    OperationStore,
    PaymentOperation,
    StoredInvocationResult,
    encode_body,
    generate_operation_id,
)

HEADER_PAYMENT_REQUIRED = "PAYMENT-REQUIRED"
HEADER_PAYMENT_RESPONSE = "PAYMENT-RESPONSE"
HEADER_PAYMENT_SIGNATURE = "PAYMENT-SIGNATURE"
HEADER_RECOVERY_KEY = "X-X402-Recovery-Key"


@dataclass(slots=True)
class InvocationResult:
    status: int
    headers: dict[str, str]
    body: str
    operation_id: str = ""
    payment_id: str = ""


class PaymentApprovalDeclined(RuntimeError):
    pass


class PaymentRetryRequired(RuntimeError):
    pass


class PaymentResultUnavailable(RuntimeError):
    pass


class PaymentOperationUnavailable(RuntimeError):
    pass


RequestSender = Callable[[str, str, dict[str, str], bytes | None], InvocationResult]


def default_request_sender(method: str, url: str, headers: dict[str, str], body: bytes | None) -> InvocationResult:
    req = urllib_request.Request(url=url, method=method.upper(), headers=headers, data=body)
    try:
        with urllib_request.urlopen(req) as resp:  # nosec - demo client intentionally issues outbound HTTP
            return InvocationResult(
                status=resp.status,
                headers=dict(resp.headers.items()),
                body=resp.read().decode("utf-8"),
            )
    except urllib_error.HTTPError as exc:
        return InvocationResult(
            status=exc.code,
            headers=dict(exc.headers.items()),
            body=exc.read().decode("utf-8"),
        )


@dataclass(slots=True)
class PaymentSkill:
    base_headers: dict[str, str] = field(default_factory=dict)
    approver: Approver = field(default_factory=CLIApprover)
    signer: Signer | None = None
    sender: RequestSender = default_request_sender
    recovery_delays: tuple[float, ...] = (0.2, 0.5, 1.0, 2.0)
    operation_store: OperationStore | None = None

    def invoke(self, method: str, url: str, body: bytes | None = None) -> InvocationResult:
        normalized_method = method.upper()
        headers = dict(self.base_headers)
        first = self.sender(normalized_method, url, headers, body)
        if first.status != 402:
            return first

        request_digest = compute_request_digest(normalized_method, url, body)
        operation = self._create_operation(normalized_method, url, headers, body, request_digest)
        self._save_operation(operation)
        payment_required = self._decode_payment_required(first.headers)
        decision = self.approver.approve(self._approval_prompt(method, url, payment_required))
        if not decision.approved:
            self._set_operation_status(
                operation,
                STATUS_APPROVAL_DECLINED,
                last_error=decision.reason or "payment was not approved",
            )
            raise PaymentApprovalDeclined(decision.reason or "payment was not approved")
        if self.signer is None:
            raise RuntimeError("payment signer is not configured")

        payment_id = generate_payment_id()
        payment_payload = self.signer.create_payment_payload(payment_id, payment_required)
        payment_id = payment_payload.payment_id
        retry_headers = dict(headers)
        retry_headers[HEADER_PAYMENT_SIGNATURE] = payment_payload.signature
        operation.payment_id = payment_id
        operation.request_digest = request_digest
        operation.signed_headers = dict(retry_headers)
        self._set_operation_status(operation, STATUS_PAYMENT_SUBMITTED)
        try:
            second = self.sender(normalized_method, url, retry_headers, body)
        except Exception as exc:
            self._set_operation_status(operation, STATUS_RESULT_PENDING, last_error=str(exc))
            return self._recover_or_retry(
                normalized_method,
                url,
                retry_headers,
                payment_id,
                body,
                request_digest,
                operation,
                retry_headers,
                exc,
            )
        if second.status == 402:
            self._set_operation_status(
                operation,
                STATUS_RETRY_REQUIRED,
                last_error="payment challenge persisted after retry",
            )
            raise PaymentRetryRequired("payment challenge persisted after retry")
        if second.status == 503 and second.headers.get(HEADER_PAYMENT_RESPONSE):
            self._set_operation_status(operation, STATUS_RESULT_PENDING)
            return self._recover_or_retry(
                normalized_method,
                url,
                retry_headers,
                payment_id,
                body,
                request_digest,
                operation,
                retry_headers,
                None,
            )
        return self._finalize_operation(operation, second)

    def recover_operation(self, operation_id: str) -> InvocationResult:
        if self.operation_store is None:
            raise RuntimeError("operation store is not configured")
        try:
            operation = self.operation_store.load(operation_id)
        except OperationNotFoundError as exc:
            raise PaymentOperationUnavailable(f"operation not found: {operation_id}") from exc

        if operation.result is not None and operation.status in {STATUS_RESULT_READY, STATUS_FAILED}:
            return InvocationResult(
                status=operation.result.status,
                headers=dict(operation.result.headers),
                body=operation.result.body,
                operation_id=operation.operation_id,
                payment_id=operation.payment_id,
            )
        if operation.status == STATUS_APPROVAL_DECLINED:
            raise PaymentApprovalDeclined(operation.last_error or "payment was not approved")
        if not operation.payment_id or not operation.request_digest:
            raise PaymentOperationUnavailable("operation does not contain a submitted payment")
        if not operation.signed_headers:
            raise PaymentOperationUnavailable("operation does not contain signed headers for recovery")

        return self._recover_or_retry(
            operation.method,
            operation.url,
            dict(operation.signed_headers),
            operation.payment_id,
            operation.body_bytes(),
            operation.request_digest,
            operation,
            dict(operation.signed_headers),
            None,
        )

    def _decode_payment_required(self, headers: dict[str, str]) -> dict[str, Any]:
        encoded = headers.get(HEADER_PAYMENT_REQUIRED, "").strip()
        if not encoded:
            raise RuntimeError("402 response is missing PAYMENT-REQUIRED header")
        raw = base64.b64decode(encoded)
        return json.loads(raw)

    def _approval_prompt(self, method: str, url: str, payment_required: dict[str, Any]) -> str:
        accepted = (payment_required.get("accepts") or [{}])[0]
        amount = accepted.get("amount", "?")
        network = accepted.get("network", "?")
        pay_to = accepted.get("payTo", "?")
        resource = payment_required.get("resource") or {}
        resource_desc = resource.get("description") or resource.get("url") or url
        return (
            f"{method.upper()} {resource_desc} requires payment "
            f"(amount={amount}, network={network}, pay_to={pay_to}). Approve?"
        )

    def _recover_payment_result(
        self,
        method: str,
        url: str,
        payment_id: str,
        body: bytes | None,
        request_digest: str,
        operation: PaymentOperation | None,
        signed_headers: dict[str, str],
        last_error: Exception | None,
    ) -> InvocationResult:
        result_url = build_result_url(url, payment_id, request_digest)
        result_headers = self._result_query_headers(signed_headers)

        for attempt in range(len(self.recovery_delays) + 1):
            try:
                result = self.sender("GET", result_url, result_headers, None)
            except Exception as exc:
                last_error = exc
                result = None

            if result is not None:
                if result.status == 202 and attempt < len(self.recovery_delays):
                    self._set_operation_status(
                        operation,
                        STATUS_RESULT_PENDING,
                        last_error=result.body or (str(last_error) if last_error is not None else ""),
                    )
                    time.sleep(self.recovery_delays[attempt])
                    continue
                if result.status < 300:
                    return self._finalize_operation(operation, result)
                raise PaymentResultUnavailable(self._extract_error_detail(result))

            if attempt < len(self.recovery_delays):
                time.sleep(self.recovery_delays[attempt])

        detail = str(last_error) if last_error is not None else "payment result is unavailable"
        raise PaymentResultUnavailable(detail)

    def _recover_or_retry(
        self,
        method: str,
        url: str,
        retry_headers: dict[str, str],
        payment_id: str,
        body: bytes | None,
        request_digest: str,
        operation: PaymentOperation | None,
        signed_headers: dict[str, str],
        last_error: Exception | None,
    ) -> InvocationResult:
        try:
            return self._recover_payment_result(method, url, payment_id, body, request_digest, operation, signed_headers, last_error)
        except PaymentResultUnavailable as exc:
            self._set_operation_status(operation, STATUS_RESULT_UNAVAILABLE, last_error=str(exc))
            return self._retry_signed_request(method, url, retry_headers, payment_id, body, request_digest, operation, signed_headers)

    def _retry_signed_request(
        self,
        method: str,
        url: str,
        retry_headers: dict[str, str],
        payment_id: str,
        body: bytes | None,
        request_digest: str,
        operation: PaymentOperation | None,
        signed_headers: dict[str, str],
    ) -> InvocationResult:
        try:
            result = self.sender(method, url, retry_headers, body)
        except Exception as exc:
            self._set_operation_status(operation, STATUS_RESULT_PENDING, last_error=str(exc))
            return self._recover_payment_result(method, url, payment_id, body, request_digest, operation, signed_headers, exc)
        if result.status == 402:
            self._set_operation_status(
                operation,
                STATUS_RETRY_REQUIRED,
                last_error="payment challenge persisted after signed retry",
            )
            raise PaymentRetryRequired("payment challenge persisted after signed retry")
        if result.status == 503 and result.headers.get(HEADER_PAYMENT_RESPONSE):
            self._set_operation_status(operation, STATUS_RESULT_PENDING)
            try:
                return self._recover_payment_result(method, url, payment_id, body, request_digest, operation, signed_headers, None)
            except PaymentResultUnavailable as exc:
                self._set_operation_status(operation, STATUS_RESULT_UNAVAILABLE, last_error=str(exc))
                raise
        return self._finalize_operation(operation, result)

    def _create_operation(
        self,
        method: str,
        url: str,
        headers: dict[str, str],
        body: bytes | None,
        request_digest: str,
    ) -> PaymentOperation:
        return PaymentOperation(
            operation_id=generate_operation_id(),
            status=STATUS_AWAITING_USER_APPROVAL,
            method=method,
            url=url,
            headers=dict(headers),
            body_b64=encode_body(body),
            request_digest=request_digest,
            created_at=str(int(time.time())),
            updated_at=str(int(time.time())),
        )

    def _result_query_headers(self, signed_headers: dict[str, str]) -> dict[str, str]:
        signature = (signed_headers or {}).get(HEADER_PAYMENT_SIGNATURE, "").strip()
        if not signature:
            return {}
        return {HEADER_RECOVERY_KEY: compute_recovery_key(signature)}

    def _save_operation(self, operation: PaymentOperation | None) -> None:
        if operation is None or self.operation_store is None:
            return
        self.operation_store.save(operation)

    def _set_operation_status(
        self,
        operation: PaymentOperation | None,
        status: str,
        *,
        last_error: str | None = None,
        result: InvocationResult | None = None,
    ) -> None:
        if operation is None:
            return
        operation.status = status
        if last_error is not None:
            operation.last_error = last_error
        if result is not None:
            operation.result = StoredInvocationResult(
                status=result.status,
                headers=dict(result.headers),
                body=result.body,
            )
        now = str(int(time.time()))
        if not operation.created_at:
            operation.created_at = now
        operation.updated_at = now
        self._save_operation(operation)

    def _finalize_operation(self, operation: PaymentOperation | None, result: InvocationResult) -> InvocationResult:
        status = STATUS_RESULT_READY if result.status < 400 else STATUS_FAILED
        self._set_operation_status(operation, status, last_error="" if result.status < 400 else result.body, result=result)
        if operation is None:
            return result
        return InvocationResult(
            status=result.status,
            headers=dict(result.headers),
            body=result.body,
            operation_id=operation.operation_id,
            payment_id=operation.payment_id,
        )

    def _extract_error_detail(self, result: InvocationResult) -> str:
        try:
            payload = json.loads(result.body)
        except json.JSONDecodeError:
            return f"payment result query failed with status {result.status}"
        error = payload.get("error")
        if isinstance(error, dict):
            detail = error.get("detail")
            if isinstance(detail, str) and detail.strip():
                return detail
        detail = payload.get("error_detail")
        if isinstance(detail, str) and detail.strip():
            return detail
        settlement_status = payload.get("settlement_status")
        if isinstance(settlement_status, str) and settlement_status.strip():
            return f"payment result unavailable: settlement_status={settlement_status}"
        return f"payment result query failed with status {result.status}"


def compute_request_digest(method: str, url: str, body: bytes | None) -> str:
    parsed = urllib_parse.urlsplit(url)
    body_bytes = body or b""
    body_digest = hashlib.sha256(body_bytes).hexdigest()
    canonical = (
        method.upper().strip()
        + "\n"
        + parsed.path.strip()
        + "\n"
        + parsed.query.strip()
        + "\n"
        + body_digest
    )
    return hashlib.sha256(canonical.encode("utf-8")).hexdigest()


def build_result_url(url: str, payment_id: str, request_digest: str) -> str:
    parsed = urllib_parse.urlsplit(url)
    result_path = f"/relay/payments/{urllib_parse.quote(payment_id)}/result"
    query = urllib_parse.urlencode({"request_digest": request_digest})
    return urllib_parse.urlunsplit((parsed.scheme, parsed.netloc, result_path, query, ""))


def compute_recovery_key(signature: str) -> str:
    return hashlib.sha256(signature.strip().encode("utf-8")).hexdigest()


def default_operation_store() -> FileOperationStore:
    return FileOperationStore(Path.home() / ".x402-payment" / "buyer_operations.json")
