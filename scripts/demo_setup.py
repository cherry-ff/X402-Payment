import argparse
import json
from pathlib import Path
from urllib import request as urllib_request


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description="Create a demo provider and publish the sample weather manifest")
    parser.add_argument("--platform-url", default="http://localhost:8080", help="Platform base URL")
    parser.add_argument(
        "--manifest",
        default=str(Path(__file__).resolve().parents[1] / "examples" / "weather_manifest.json"),
        help="Manifest JSON file to submit",
    )
    parser.add_argument(
        "--display-name",
        default="Demo Weather Provider",
        help="Provider display name",
    )
    return parser.parse_args()


def request_json(url: str, method: str, payload: dict | None = None, headers: dict[str, str] | None = None) -> dict:
    body = None if payload is None else json.dumps(payload).encode("utf-8")
    req = urllib_request.Request(
        url=url,
        method=method,
        data=body,
        headers={"Content-Type": "application/json", **(headers or {})},
    )
    with urllib_request.urlopen(req) as resp:  # nosec - local demo script issues explicit HTTP requests
        return json.loads(resp.read().decode("utf-8"))


def main() -> int:
    args = parse_args()
    manifest_path = Path(args.manifest)
    manifest = json.loads(manifest_path.read_text(encoding="utf-8"))

    provider = request_json(
        f"{args.platform_url}/platform/providers",
        "POST",
        {
            "display_name": args.display_name,
            "default_network": manifest["network"],
            "default_asset": "usdc",
            "default_pay_to": manifest["pay_to"],
            "allowed_pay_to_addresses": [manifest["pay_to"]],
        },
    )
    provider_id = provider["provider"]["provider_id"]
    api_key = provider["api_key"]

    auth_headers = {"Authorization": f"Bearer {api_key}"}
    request_json(
        f"{args.platform_url}/platform/providers/{provider_id}/manifests",
        "POST",
        manifest,
        headers=auth_headers,
    )
    publish = request_json(
        f"{args.platform_url}/platform/providers/{provider_id}/manifests/{manifest['interface_id']}/publish",
        "POST",
        {},
        headers=auth_headers,
    )

    relay_url = f"{args.platform_url}{publish['path_pattern']}"
    print(
        json.dumps(
            {
                "provider_id": provider_id,
                "api_key": api_key,
                "relay_url": relay_url,
                "buyer_command": f"python -m buyer GET {relay_url}",
            },
            ensure_ascii=True,
            indent=2,
        )
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
