import tempfile
import unittest
from pathlib import Path

from buyer.state import FileOperationStore, PaymentOperation, STATUS_PAYMENT_SUBMITTED, encode_body


class FileOperationStoreTests(unittest.TestCase):
    def test_round_trip_operation(self):
        with tempfile.TemporaryDirectory() as tmpdir:
            store = FileOperationStore(Path(tmpdir) / "buyer-ops.json")
            operation = PaymentOperation(
                operation_id="op_demo_1",
                status=STATUS_PAYMENT_SUBMITTED,
                method="POST",
                url="http://example.com/relay/providers/checkout/v1/charge",
                headers={"Content-Type": "application/json"},
                body_b64=encode_body(b'{"order_id":"ord_1"}'),
                payment_id="pay_demo_1",
                request_digest="digest_1",
                signed_headers={"PAYMENT-SIGNATURE": "signed"},
                created_at="1",
                updated_at="2",
            )

            store.save(operation)
            loaded = store.load("op_demo_1")

            self.assertEqual("pay_demo_1", loaded.payment_id)
            self.assertEqual("POST", loaded.method)
            self.assertEqual(b'{"order_id":"ord_1"}', loaded.body_bytes())


if __name__ == "__main__":
    unittest.main()
