#!/usr/bin/env python3
"""Tests for AWG endpoint → nft bypass_ip sync."""
from __future__ import annotations

import os
import sys
import unittest

sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))

from node_agent.bypass_sync import parse_awg_dump  # noqa: E402

# awg show awg0 dump：首行接口，之后每个 peer 一行（tab 分隔）
DUMP = "\t".join(
    [
        "privkey",
        "pubkey",
        "51820",
        "off",
    ]
) + "\n" + "\t".join(
    [
        "peerkey1",
        "(none)",
        "36.44.100.197:52984",
        "10.66.0.17/32",
        "1734300000",
        "1347000",
        "6546000",
        "off",
    ]
) + "\n" + "\t".join(
    [
        "peerkey2",
        "(none)",
        "(none)",
        "10.66.0.18/32",
        "0",
        "0",
        "0",
        "off",
    ]
)


class AwgDumpParseTests(unittest.TestCase):
    def test_interface_line_is_not_an_endpoint(self) -> None:
        ips = parse_awg_dump(DUMP)
        self.assertNotIn("51820", ips)

    def test_peer_endpoint_extracted(self) -> None:
        self.assertEqual(parse_awg_dump(DUMP), ["36.44.100.197"])

    def test_none_endpoint_ignored(self) -> None:
        self.assertEqual(parse_awg_dump(DUMP).count("(none)"), 0)

    def test_garbage_ignored(self) -> None:
        self.assertEqual(parse_awg_dump("not\t a\tdump\n"), [])


if __name__ == "__main__":
    unittest.main()
