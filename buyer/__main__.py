import argparse
import json
import sys

from .approval import CLIApprover
from .signer import DemoSigner
from .state import FileOperationStore
from .skill import (
    PaymentApprovalDeclined,
    PaymentOperationUnavailable,
    PaymentResultUnavailable,
    PaymentRetryRequired,
    PaymentSkill,
    default_operation_store,
)


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="Phase 1 Python x402 buyer demo")
    parser.add_argument("method", nargs="?", help="HTTP method, for example GET")
    parser.add_argument("url", nargs="?", help="Target relay URL")
    parser.add_argument("--body", default="", help="Optional UTF-8 request body")
    parser.add_argument(
        "--header",
        action="append",
        default=[],
        help="Additional request header in KEY=VALUE form. May be repeated.",
    )
    parser.add_argument(
        "--demo-signature",
        default="good-signature",
        help="Signature string used by DemoSigner for local fake facilitator demos",
    )
    parser.add_argument(
        "--state-file",
        default="",
        help="Optional buyer operation state file. Defaults to ~/.x402-payment/buyer_operations.json",
    )
    parser.add_argument(
        "--recover-operation",
        default="",
        help="Recover a previously submitted payment operation by operation_id",
    )
    return parser.parse_args()


def parse_headers(items: list[str]) -> dict[str, str]:
    headers: dict[str, str] = {}
    for item in items:
        if "=" not in item:
            raise ValueError(f"invalid header {item!r}, expected KEY=VALUE")
        key, value = item.split("=", 1)
        headers[key.strip()] = value.strip()
    return headers


def main() -> int:
    args = parse_args()
    try:
        headers = parse_headers(args.header)
    except ValueError as exc:
        print(str(exc), file=sys.stderr)
        return 2

    operation_store = default_operation_store() if not args.state_file else FileOperationStore(args.state_file)
    skill = PaymentSkill(
        base_headers=headers,
        approver=CLIApprover(),
        signer=DemoSigner(signature_value=args.demo_signature),
        operation_store=operation_store,
    )
    try:
        if args.recover_operation:
            result = skill.recover_operation(args.recover_operation)
        else:
            if not args.method or not args.url:
                print("method and url are required unless --recover-operation is used", file=sys.stderr)
                return 2
            result = skill.invoke(args.method, args.url, body=args.body.encode("utf-8") or None)
    except PaymentApprovalDeclined as exc:
        print(f"payment declined: {exc}", file=sys.stderr)
        return 3
    except PaymentRetryRequired as exc:
        print(f"payment retry failed: {exc}", file=sys.stderr)
        return 4
    except PaymentResultUnavailable as exc:
        print(f"payment result unavailable: {exc}", file=sys.stderr)
        return 5
    except PaymentOperationUnavailable as exc:
        print(f"payment operation unavailable: {exc}", file=sys.stderr)
        return 6

    print(
        json.dumps(
            {
                "status": result.status,
                "headers": result.headers,
                "body": result.body,
                "operation_id": result.operation_id,
                "payment_id": result.payment_id,
            },
            ensure_ascii=True,
            indent=2,
        )
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
