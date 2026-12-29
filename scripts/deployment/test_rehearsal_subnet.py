import json
from importlib.machinery import SourceFileLoader
from pathlib import Path
import unittest
from unittest.mock import patch


prepare = SourceFileLoader(
    "prepare_rehearsal", str(Path(__file__).with_name("play2go-prepare-rehearsal.py"))
).load_module()


class RehearsalSubnetTest(unittest.TestCase):
    def select(self, networks, routes=()):
        responses = ["network-id", json.dumps(networks), json.dumps(routes)]
        with patch.object(prepare, "invoke", side_effect=responses):
            return str(prepare.subnet())

    def test_missing_and_null_ipam(self):
        networks = [
            {}, {"IPAM": None}, {"IPAM": {}}, {"IPAM": {"Config": None}},
            {"IPAM": {"Config": [None, {}, {"Subnet": None}]}},
        ]
        self.assertEqual(self.select(networks), "172.30.250.0/28")

    def test_excludes_docker_and_host_route_overlaps(self):
        networks = [
            {"IPAM": {"Config": None}},
            {"IPAM": {"Config": [
                {"Subnet": "fd00::/64"}, {"Subnet": "172.30.250.8/29"},
                {"Subnet": "172.30.249.0/24"},
            ]}},
        ]
        routes = [{"dst": "default"}, {"dst": None}, {"dst": "172.30.248.5/32"}]
        self.assertEqual(self.select(networks, routes), "172.30.247.0/28")

    def test_no_free_subnet(self):
        with self.assertRaisesRegex(ValueError, "no free internal subnet"):
            self.select([], [{"dst": "172.30.0.0/16"}])

    def test_invalid_subnet_is_not_ignored(self):
        with self.assertRaises(ValueError):
            self.select([{"IPAM": {"Config": [{"Subnet": "invalid"}]}}])
