"""Opt-in synthetic scale check. Requires the disposable strict test services."""
import time
import unittest

from test_strict_review import StrictCase
from test_workflow import call


def add_scale_rules(case, data):
    tag = next(t for t in call("GET", "/tags", case.owner)["items"] if not t["is_global"])
    version = call("POST", "/rule-versions", case.owner, dict(tag_id=tag["id"], name=case.run_name))["id"]
    path = "/rule-versions/" + version
    ids = []
    for i in range(37):
        point = call("POST", path + "/points", case.owner, dict(
            code=f"S{i}", title=f"合成巡检 {i}", category="维保", rule_type="custom",
            standard=f"核对第{i}项记录的巡检次数。", severity="normal", suggestion="补充记录。"))
        ids.append(point["id"])
    call("POST", path + "/publish", case.owner, {})
    data["selections"] = [dict(tag_id=tag["id"], version_id=version, point_ids=ids)]


class StrictScale(StrictCase):
    def test_17_deliveries_one_contract_and_41_points(self):
        self.check_scale(legacy_self_check=True)

    def test_default_review_has_same_full_coverage(self):
        self.check_scale(legacy_self_check=False)

    def check_scale(self, legacy_self_check):
        data = self.data("scale", scale=True)
        if not legacy_self_check:
            del data["strict_full_text"]
        add_scale_rules(self, data)
        started = time.monotonic()
        path = self.submit(data)
        report = self.finish(path, timeout=300, legacy_self_check=legacy_self_check)
        elapsed = time.monotonic() - started
        trace = self.trace()
        print(f"synthetic 17+1, legacy_self_check={legacy_self_check}: {elapsed:.3f}s",
              {stage: len(rows) for stage, rows in trace.items()})
        self.assertEqual(len(report["points"]), 41)
        coverage = report["coverage"]
        self.assertEqual((coverage["reviewed_files"], coverage["reviewed_segments"],
                          coverage["rule_review"]["total_units"]), (18, 1013, 1020))
        self.assertEqual(self.verify_originals(report, trace), 41820)
        self.check_cross(report)
        self.check_snapshots(path, report)


if __name__ == "__main__":
    unittest.main(verbosity=2)
