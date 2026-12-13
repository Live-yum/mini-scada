import unittest

from native_offline_smoke import attest_proc_tables, loopback_only, multipart


class NetworkEvidenceTest(unittest.TestCase):
    def test_loopback_is_allowed(self):
        loopback_only([{"ifname": "lo", "flags": ["UP"]}], [
            [{"dev": "lo", "type": "local"}],
            [{"dev": "lo", "type": "local"}, {"type": "unreachable"}],
        ])

    def test_cannot_report_offline_with_egress_link_or_route(self):
        lo = {"ifname": "lo", "flags": ["UP"]}
        for links, routes in [
            ([lo, {"ifname": "eth0", "flags": ["UP"]}], [[]]),
            ([lo], [[{"dev": "eth0", "dst": "default"}]]),
            ([lo], [[{"dst": "default"}]]),
            ([{"ifname": "lo", "flags": []}], [[]]),
        ]:
            with self.subTest(links=links, routes=routes), self.assertRaises(RuntimeError):
                loopback_only(links, routes)

    def test_proc_proof_is_loopback_only_and_fails_closed(self):
        dev = "Inter-| receive | transmit\nface | bytes | bytes\n lo: " + "0 " * 16
        v4 = "Iface Destination Gateway Flags RefCnt Use Metric Mask MTU Window IRTT\n"
        v6 = "0 " * 9 + "lo\n"
        attest_proc_tables(dev, v4, v6, 0x49)
        for tables in [
            (dev + "\n eth0: " + "0 " * 16, v4, v6, 0x49),
            (dev, v4 + "eth0 " + "0 " * 10, v6, 0x49),
            (dev, v4, "0 " * 9 + "eth0\n", 0x49),
            (dev + "\n partial", v4, v6, 0x49),
            (dev, "", v6, 0x49),
            (dev, v4, "unknown", 0x49),
            (dev, v4, v6, 0x8),
        ]:
            with self.subTest(tables=tables), self.assertRaises(RuntimeError):
                attest_proc_tables(*tables)

    def test_multipart_does_not_use_private_filename(self):
        raw, header = multipart(b"MGP-ASSET", 17)
        boundary = header.split("boundary=")[1]
        self.assertIn(b'name="expectedVersion"\r\n\r\n17', raw)
        self.assertIn(b'filename="smoke-fixture.mgp"', raw)
        self.assertTrue(raw.endswith(b"MGP-ASSET\r\n--" + boundary.encode() + b"--\r\n"))


if __name__ == "__main__":
    unittest.main()
