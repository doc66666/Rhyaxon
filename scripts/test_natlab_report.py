"""Checks for trial evidence reconciliation. No network required."""
import importlib.util
from pathlib import Path
import tempfile
import unittest

spec = importlib.util.spec_from_file_location("report", Path(__file__).with_name("natlab-report.py"))
report = importlib.util.module_from_spec(spec)
spec.loader.exec_module(report)


def event(src, dst, kind, **fields):
    return dict(At="now", Batch="ABCDEFGHIJKL", Role=src, Peer=dst, Kind=kind, **fields)


def proof(src, dst, path, digit):
    meta = dict(Path=path, Hash=digit * 64, Bytes=196639)
    return [event(src, dst, "sent", **meta), event(dst, src, "received", **meta)]


def summary(rows):
    return list(report.reconcile(rows, "AS"))[0]


class TestReports(unittest.TestCase):
    def test_match_ice_by_round_and_port_comparisons(self):
        start = event("A", "", "start-auto")
        check = dict(state="timeout",Sent4=8,Received4=0,Received6=0,responses=0)
        data = dict(round="ABCDEFGHIJKL", main=check)
        a = event("A","S","ice",ICE=data)
        b = event("S","A","ice",ICE=data)
        port = event("A","S","port-check",Comparison="different-port")
        rows = [start,a,port,port,dict(port,Comparison="unknown")]
        self.assertEqual(summary(rows)["no_inbound"],0)
        r = summary(rows+[b])
        self.assertEqual((r["different_port"],r["same_endpoint"],r["no_inbound"]),(1,0,1))
        r = summary(rows+[dict(b,ICE=dict(data,main=dict(check,Received4=1,learned4=1)))])
        self.assertEqual((r["no_inbound"],r["learned_rounds"]),(0,1))

    def test_duplicate_exports_do_not_inflate_counts(self):
        rows = proof("S", "A", "quic4", "c") + proof("A", "S", "relay", "a")
        r = summary(rows + rows)
        self.assertEqual([r[k] for k in ("forward", "reverse", "quic4", "relay", "bytes")],
                         [1, 1, 1, 1, 393278])

    def test_unmatched_or_inconsistent_evidence(self):
        sent, received = proof("S", "A", "quic4", "b")
        self.assertEqual(summary([received])["receiver_only"], 1)
        self.assertEqual(summary([sent,dict(received,Path="relay")])["receiver_only"], 0)
        for rows in ([sent], [received], [sent, dict(received, Path="relay")],
                     [sent, received, dict(received, Bytes=1)]):
            r = summary(rows)
            self.assertEqual((r["bytes"], r["unmatched"]), (0, 1))

    def test_ice_and_delivery_independent(self):
        data = dict(round="ABCDEFGHIJKL", main={"state":"selected"}, quic="authenticated")
        start = event("A", "", "start-auto")
        r = summary([start, event("A","S","ice",ICE=data),event("S","A","ice",ICE=data)]
                    + proof("A","S","relay","a"))
        self.assertEqual((r["both_authenticated"], r["relay"], r["quic4"]), (1, 1, 0))
        self.assertIn("仅验证了中继",report.dashboard([r], False))
        rows = proof("A","S","quic6","a") + proof("S","A","relay","b")
        self.assertIn("仅单向验证直传",report.dashboard([summary(rows)],False))
        rows += proof("S","A","quic4","c")
        self.assertIn("双向直传已验证",report.dashboard([summary(rows)],False))

    def test_unreached_peer_and_incomplete_line(self):
        contact = event("A", "S", "failed")
        rows = [contact] + proof("A", "S", "relay", "d") + [dict(contact, At="later")]
        r = summary(rows)
        self.assertEqual((r["before_contact"], r["after_contact"]), (1, 1))
        with tempfile.TemporaryDirectory() as d:
            p = Path(d) / "test.jsonl"
            p.write_text('{}\n{"incomplete":', encoding="utf-8")
            self.assertEqual(list(report.read_records([p], True)), [{}])

    def test_dashboard_waits_for_proof(self):
        rows = [event("A", "", "start-auto"), event("A", "G", "failed")]
        rows += proof("S", "A", "quic4", "d") + proof("A", "S", "relay", "a")
        results = list(report.reconcile(rows, "ASGD"))
        view = report.dashboard(results, True)
        self.assertIn("1 / 6", view)
        self.assertEqual(view.count("尚无互通证据"), 5)
        self.assertNotIn("d" * 64, view)
        self.assertNotIn('http-equiv="refresh"', report.dashboard(results, False))


if __name__ == "__main__":
    unittest.main()
