import base64
import json
import secrets
from dataclasses import dataclass
from typing import Any


@dataclass(slots=True)
class PaymentPayload:
    payment_id: str
    signature: str


class Signer:
    """Signer boundary for buyer-side payment payload creation."""

    def create_payment_payload(self, payment_id: str, payment_required: dict[str, Any]) -> PaymentPayload:
        raise NotImplementedError("Wire the real x402 signer here")


@dataclass(slots=True)
class DemoSigner(Signer):
    signature_value: str = "good-signature"

    def create_payment_payload(self, payment_id: str, payment_required: dict[str, Any]) -> PaymentPayload:
        accepts = payment_required.get("accepts", [])
        if not accepts:
            raise ValueError("payment_required.accepts must contain at least one payment option")

        accepted = accepts[0]
        payload: dict[str, Any] = {
            "x402Version": int(payment_required.get("x402Version", 2)),
            "payload": {
                "signature": self.signature_value,
            },
            "accepted": {
                "scheme": accepted["scheme"],
                "network": accepted["network"],
                "asset": accepted["asset"],
                "amount": accepted["amount"],
                "payTo": accepted["payTo"],
                "maxTimeoutSeconds": int(accepted.get("maxTimeoutSeconds", 300)),
            },
            "extensions": {
                "payment-identifier": {
                    "info": {
                        "required": True,
                        "id": payment_id,
                    }
                }
            },
        }
        if "extra" in accepted:
            payload["accepted"]["extra"] = accepted["extra"]

        encoded = base64.b64encode(json.dumps(payload).encode("utf-8")).decode("utf-8")
        return PaymentPayload(payment_id=payment_id, signature=encoded)


def generate_payment_id() -> str:
    return "pay_demo_" + secrets.token_urlsafe(12).replace("-", "_")
