import base64
import json
import secrets
import tempfile
from dataclasses import asdict, dataclass, field
from pathlib import Path
from typing import Protocol

STATUS_AWAITING_USER_APPROVAL = "awaiting_user_approval"
STATUS_APPROVAL_DECLINED = "approval_declined"
STATUS_PAYMENT_SUBMITTED = "payment_submitted"
STATUS_RESULT_PENDING = "result_pending"
STATUS_RESULT_READY = "result_ready"
STATUS_RESULT_UNAVAILABLE = "result_unavailable"
STATUS_FAILED = "failed"
STATUS_RETRY_REQUIRED = "retry_required"


@dataclass(slots=True)
class StoredInvocationResult:
    status: int
    headers: dict[str, str]
    body: str


@dataclass(slots=True)
class PaymentOperation:
    operation_id: str
    status: str
    method: str
    url: str
    headers: dict[str, str]
    body_b64: str
    payment_id: str = ""
    request_digest: str = ""
    signed_headers: dict[str, str] = field(default_factory=dict)
    result: StoredInvocationResult | None = None
    last_error: str = ""
    created_at: str = ""
    updated_at: str = ""

    def body_bytes(self) -> bytes | None:
        if not self.body_b64:
            return None
        return base64.b64decode(self.body_b64.encode("utf-8"))

    def to_dict(self) -> dict:
        return asdict(self)

    @classmethod
    def from_dict(cls, payload: dict) -> "PaymentOperation":
        result = payload.get("result")
        return cls(
            operation_id=str(payload.get("operation_id", "")).strip(),
            status=str(payload.get("status", "")).strip(),
            method=str(payload.get("method", "")).strip(),
            url=str(payload.get("url", "")).strip(),
            headers=dict(payload.get("headers") or {}),
            body_b64=str(payload.get("body_b64", "")).strip(),
            payment_id=str(payload.get("payment_id", "")).strip(),
            request_digest=str(payload.get("request_digest", "")).strip(),
            signed_headers=dict(payload.get("signed_headers") or {}),
            result=StoredInvocationResult(**result) if isinstance(result, dict) else None,
            last_error=str(payload.get("last_error", "")).strip(),
            created_at=str(payload.get("created_at", "")).strip(),
            updated_at=str(payload.get("updated_at", "")).strip(),
        )


class OperationStore(Protocol):
    def save(self, operation: PaymentOperation) -> None: ...

    def load(self, operation_id: str) -> PaymentOperation: ...


class OperationNotFoundError(KeyError):
    pass


class MemoryOperationStore:
    def __init__(self) -> None:
        self._items: dict[str, PaymentOperation] = {}

    def save(self, operation: PaymentOperation) -> None:
        self._items[operation.operation_id] = PaymentOperation.from_dict(operation.to_dict())

    def load(self, operation_id: str) -> PaymentOperation:
        operation = self._items.get(operation_id)
        if operation is None:
            raise OperationNotFoundError(operation_id)
        return PaymentOperation.from_dict(operation.to_dict())


class FileOperationStore:
    def __init__(self, path: str | Path) -> None:
        self._path = Path(path).expanduser()

    def save(self, operation: PaymentOperation) -> None:
        records = self._read_all()
        records[operation.operation_id] = operation.to_dict()
        self._write_all(records)

    def load(self, operation_id: str) -> PaymentOperation:
        records = self._read_all()
        payload = records.get(operation_id)
        if not isinstance(payload, dict):
            raise OperationNotFoundError(operation_id)
        return PaymentOperation.from_dict(payload)

    def _read_all(self) -> dict[str, dict]:
        if not self._path.exists():
            return {}
        raw = self._path.read_text(encoding="utf-8").strip()
        if not raw:
            return {}
        payload = json.loads(raw)
        if not isinstance(payload, dict):
            return {}
        return payload

    def _write_all(self, payload: dict[str, dict]) -> None:
        self._path.parent.mkdir(parents=True, exist_ok=True)
        with tempfile.NamedTemporaryFile("w", encoding="utf-8", dir=self._path.parent, delete=False) as handle:
            json.dump(payload, handle, ensure_ascii=True, indent=2, sort_keys=True)
            handle.write("\n")
            temp_path = Path(handle.name)
        temp_path.replace(self._path)


def encode_body(body: bytes | None) -> str:
    if not body:
        return ""
    return base64.b64encode(body).decode("utf-8")


def generate_operation_id() -> str:
    return "op_demo_" + secrets.token_urlsafe(10).replace("-", "_")
