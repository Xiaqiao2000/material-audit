"""Loopback-only OpenAI-compatible fixture used by the integration test."""
import base64
import hashlib
import json
import os
import struct
import time
from threading import Lock
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer


STRICT_ANCHORS = ("总结共巡检两次", "明细仅巡检一次", "末片签收", "合同要求")


def expand_synthesis_ledger(task):
    """Independently decode the compact final, preserving physical cells and flags."""
    assert task["synthesis_protocol"] == 3 and "origins" not in task
    files = {f["ref"]: f["contract"] for f in task["file_inventory"]}
    headers = {h["ref"]: h for h in task.get("table_defs", [])}
    labels = dict(C="conflict", U="uncertain", G="group_context", N="scope_only")
    rows, units = [], set()
    for pos, wire in enumerate(task["evidence"], 1):
        assert 4 <= len(wire) <= 6
        index, text, marks, (unit, file, batch, start, location) = wire[:4]
        assert index == pos and text and unit > 0 and unit not in units
        assert 0 < batch <= len(task["batch_findings"]) and start >= 0
        units.add(unit)
        row = dict(index=index, text=text, unit=unit, file=file, batch=batch, start=start,
                   position=location, contract=files[file])
        for m in marks:
            assert labels[m] not in row
            row[labels[m]] = True
        if len(wire) >= 5 and wire[4] is not None:
            grid = wire[4]
            ref, number, cells = grid[:3]
            h = headers[ref]
            assert h["file"] == file and number > 0 and len(grid) in (3, 4)
            table = {k: v for k, v in h.items() if k not in ("file", "ref")}
            table.update(row=number, cells=[])
            if len(grid) == 4:
                assert not table.keys() & grid[3].keys()
                table.update(grid[3])
            for cell in cells:
                assert len(cell) in (3, 5)
                table["cells"].append(cell[:3])
                if len(cell) == 5:
                    origin = f"R{number}C{cell[0]}"
                    assert origin not in table.setdefault("through", {})
                    table["through"][origin] = cell[3:]
            row["table"] = table
        if len(wire) == 6:
            assert not row.keys() & wire[5].keys()
            row.update(wire[5])
        rows.append(row)
    for finding in task["batch_findings"]:
        for ref in finding["citation_indices"]:
            assert 1 <= ref <= len(rows) and rows[ref-1]["batch"] == finding["batch"]
    task["evidence"] = rows


class Handler(BaseHTTPRequestHandler):
    contract_calls = {}
    billing_faults = set()
    contract_lock = Lock()
    review_calls = {}
    review_lock = Lock()
    point_faults = set()
    point_calls = {}
    reconciliation_calls = {}
    strict_calls = {}

    def log_message(self, fmt, *args):
        pass

    def count_reconciliation_call(self, name, stage):
        with self.review_lock:
            counts = self.reconciliation_calls.setdefault(name, {})
            counts[stage] = counts.get(stage, 0) + 1
            return counts[stage]

    def do_GET(self):
        # Only the synthetic reviews expose loopback counters.
        prefix = "/fixture/counts/"
        if not self.path.startswith((prefix + "reconcile-", prefix + "strict-")):
            self.send_error(404)
            return
        with self.review_lock:
            name = self.path[len(prefix):]
            source = self.strict_calls if name.startswith("strict-") else self.reconciliation_calls
            counts = source.get(name)
            encoded = json.dumps(counts).encode()
        if counts is None:
            self.send_error(404)
            return
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(encoded)))
        self.end_headers()
        self.wfile.write(encoded)

    def strict_call(self, name, stage, entry):
        # Never retain document text or complete model requests. Tests can
        # match every received slice independently using its SHA-256 digest.
        with self.review_lock:
            calls = self.strict_calls.setdefault(name, dict(reading=[], verifying=[], synthesizing=[])).setdefault(stage, [])
            calls.append(entry)
            count = len(calls)
        if name.startswith("strict-flow-") and count == 1:
            time.sleep(.2)  # make all three running stages observable over HTTP
        if name.startswith("strict-cancel-") and stage == "verifying" and count == 2:
            time.sleep(1)
        return count

    def table_fixture(self, task):
        # Only local synthetic inputs are interpreted here. Real table semantics
        # are supplied by the configured text model, never this fixture.
        reply = dict(batch_id=task["batch_id"])
        if task["task"] == "table_map":
            label = next(iter((task.get("context_rows") or task["rows"])[0]["cells"].values()))
            reply.update(kind="form", headers=[], reason="合成表单", other_numeric_columns=task.get("numeric_columns") or [])
            if label.startswith("strict-grid-"):
                with self.review_lock:
                    counter = self.strict_calls.setdefault(label, dict(reading=[], verifying=[], synthesizing=[]))
                    maps = counter.setdefault("maps", [])
                    maps.append(len(task["rows"]))
                    first = len(maps) == 1
                if ("legend" in label or "bulk" in label and task.get("symbol_columns")) and task["width"] == 2:
                    expected = [{"column": 2, "symbol": v} for v in ("√", "○")]
                    if task.get("symbol_columns") != expected:
                        return "{}"
                    entries = [dict(x, row=2, quote=x["symbol"] + meaning)
                               for x, meaning in zip(expected, ("外勤", "内勤"))]
                    if "wronglegend" in label:
                        entries[1]["quote"] = "○未办理"
                    if "nolegend" in label:
                        entries = [dict(x, row=0, quote="") for x in expected]
                    if "droplegend" in label:
                        entries.pop()
                    reply.update(kind="checklist", headers=[2], reason="合成符号表", legends=entries)
                    return json.dumps(reply, ensure_ascii=False)
                if "bulk" in label and task["width"] == 4:
                    reply.update(kind="form", headers=[2], reason="合成多列表单。")
                    return json.dumps(reply, ensure_ascii=False)
                if "bulk" in label and task["width"] == 3:
                    reply.update(kind="checklist", headers=[2], reason="标记与同一行的内容对应。")
                    return json.dumps(reply, ensure_ascii=False)
                if "ledger" in label or "bulk" in label and task["width"] == 2:
                    reply.update(kind="ledger", headers=[2], reason="本表为共享数量台账。")
                    if "ledgergap" in label and first:
                        reply["other_numeric_columns"] = []
                    return json.dumps(reply, ensure_ascii=False)
                if "slow" in label:
                    time.sleep(.9)
                reply.update(kind="score", headers=[2], other_numeric_columns=[], calculation="sum", total=[6, 7], groups=[
                    dict(item=2, group=1, actual=7, levels=[4, 5, 6], limit=3, rows=[3, 4, 5])])
                if "drop" in label and first:
                    reply["groups"][0]["rows"].pop()
                if "badheader" in label:
                    reply.update(headers=[520])
                if "unclear" in label:
                    reply.update(kind="uncertain", groups=[], total=[])
                if "bulk" in label and task["width"] == 8:
                    reply.update(headers=[2], total=[21, 8], groups=[dict(
                        item=2, group=1, actual=8, levels=[4, 5, 6, 7], limit=3, rows=list(range(3, 21)))])
                if "matrix" in label or "bulk" in label and task["width"] == 20:
                    reply.update(headers=[2, 3], total=[4, 19], groups=[
                        dict(item=j + 1, group=j, actual=j + 2, subtotal=j + 3, rows=rs,
                             caps=["（10点）"] * len(rs))
                        for j, rs in [(7, [4, 5, 6, 7]), (11, [4, 5, 7, 8, 9]), (15, [4, 5, 6, 7])]])
                    if "omitlane" in label and first:
                        reply["groups"].pop()
            return json.dumps(reply, ensure_ascii=False)
        name = task["file"].split(".")[0]
        items = task["items"]
        stage = task["task"]
        with self.review_lock:
            counter = self.strict_calls.setdefault(name, dict(reading=[], verifying=[], synthesizing=[]))
            counter.setdefault("rubric", []).append(bool(task.get("rubric")) and all(
                int(item["cell"].split("C")[0][1:]) in [r["row"] for r in task["rubric"]]
                for item in items) and all(s.get("table", {}).get("kind") != "score" for s in task["evidence"]))
            batches = counter.setdefault(stage, [])
            batches.append([v["cell"] for v in items])
            first = len(batches) == 1
        results = []
        for n, item in enumerate(items):
            sources = [s["index"] for s in task["evidence"] if
                       ("明细仅巡检一次" if n == 0 else "末片签收") in s["text"] and not s["contract"]]
            if n == 0:
                sources.extend(s["index"] for s in task["evidence"] if "总结共巡检两次" in s["text"])
            if "legend" in name and n == 1 and stage == "score_review":
                sources = [s["index"] for s in task["evidence"] if "符号明细乙" in s["text"]
                           and any(x.get("quote") == "○内勤" for x in s.get("table", {}).get("symbols", []))]
            if "bulk" in name and n == 0:
                sources.extend(s["index"] for s in task["evidence"] if "☐是 ☑否" in s["text"] or
                               "共用明细乙" in s["text"] and s.get("table", {}).get("through"))
            if "bulk" in name and n == 1 and stage == "score_review":
                sources.extend(s["index"] for s in task["evidence"] if "符号明细乙" in s["text"]
                               and any(x.get("quote") == "○内勤" for x in s.get("table", {}).get("symbols", [])))
            choices = {s["index"]: s["text"] for s in task["evidence"]}
            judgment = "conflict" if any("明细仅巡检一次" in choices[x] or "☐是 ☑否" in choices[x]
                                         for x in sources) else "support"
            if stage == "score_synthesis":
                sources = [i for r in item["observations"] for i in r["sources"]]
                judgment = "conflict" if any(x["judgment"] == "conflict" for x in item["observations"]) else "support"
            entry = dict(cell=item["cell"], judgment=judgment if sources else "unrelated",
                         reason="核对范围与执行记录。", sources=sources)
            results.append(entry)
        if "missitem" in name and first and stage == "score_review":
            results.pop()
        if "wrongref" in name and first and stage == "score_review":
            results[0]["sources"] = [99999]
        if "wrongbatch" in name and first and stage == "score_review":
            reply["batch_id"] = "old"
        if "conflictgap" in name and stage == "score_synthesis":
            results[0]["sources"].pop()
        return json.dumps(dict(reply, results=results), ensure_ascii=False)

    def audit_windows(self, task, model):
        # Each new request covers multiple points and one window of originals.
        # Compare with the independent, earlier full-text reading requests.
        units = task["units"]
        indexes = [u["index"] for u in units if u["text"].strip()]
        if not task["batch_id"] or indexes != list(range(1, task["unit_count"] + 1)):
            return "{}"
        files = {f["ref"]: f for f in task["files"]}
        rows, batch_id = [], task["batch_id"]
        for point in task["points"]:
            checks = dict(support=[], conflict=[], uncertain=[], unrelated=[])
            refs, facts = [], []
            reason = "按原件核对。"
            for u in units:
                file = files[u["file"]]
                name, text, n = file["name"], u["text"], u["index"]
                status = "uncertain"
                if model in ("point-review-fixture", "full-review-fixture"):
                    key = hashlib.sha256((name + "\n" + text.strip()).encode()).hexdigest()[:16]
                    with self.review_lock:
                        attempt = self.review_calls.get(key, 0)
                    if not attempt:
                        return "{}"
                    kind = "合同" if file["contract"] else "材料"
                    facts.append([name, f"{kind}第{attempt}次核验 {key}", text.strip()[-20:]])
                if model == "point-review-fixture":
                    status = tuple(checks)[hashlib.sha256((point["id"] + text).encode()).digest()[0] % 4]
                    if "XQ21" in text:
                        if "XQ21" in facts[-1][1] + facts[-1][2]:
                            return "{}"
                        status = "conflict"
                    if name.startswith("citation-"):
                        status = "support"
                if model == "tail-comparison-fixture" and ("巡检两次" in text or "仅巡检一次" in text):
                    status = "conflict"
                checks[status].append(n)
                if status != "unrelated" and (not refs or status == "conflict"):
                    refs.append(dict(index=n))
            if model == "full-review-fixture" and len(units) <= 16:
                reason = json.dumps(facts, ensure_ascii=False)
            row = dict(point_id=point["id"], segment_checks=checks, reason=reason, citations=refs)
            if model == "point-review-fixture":
                name = task["files"][0]["name"]
                batch = task["batch"]
                key = (name, point["id"], batch)
                with self.review_lock:
                    attempt = self.point_calls.get(key, 0) + 1
                    self.point_calls[key] = attempt
                row["reason"] = f"合成第{batch}批第{attempt}次。"
                if point["category"] == "timeline" and attempt == 1:
                    if name.startswith("recover-") and batch == 2:
                        checks["support"].append(1)
                    if name.startswith("citation-"):
                        refs[0]["quote"] = "不存在的模拟引文。"
                    for u in units:
                        n, text = u["index"], u["text"]
                        if "回执漏号" in text:
                            next(group for group in checks.values() if n in group).remove(n)
                        if "回执重号" in text:
                            checks["support"].append(n)
                        if "回执越界" in text:
                            checks["support"].append(len(units) + 1)
                        if "回执旧版" in text:
                            del row["segment_checks"]
                        if "回执错批" in text:
                            batch_id = "another-batch"
            rows.append(row)
        return json.dumps(dict(batch_id=batch_id, results=rows), ensure_ascii=False)

    def grouped_reply(self, task, content):
        """Convert the synthetic per-row oracle into explicit evidence groups."""
        if task.get("review_unit") != "group":
            return content
        result = json.loads(content)
        groups = task["groups"]
        expected = 1
        for i, group in enumerate(groups, 1):
            assert group["first"] == expected
            if "key" in group:
                assert group["key"] == chr(64 + group["group"])
            else:
                assert group["group"] == i
            assert 1 <= group["last"] - expected + 1 <= 12
            for slot, unit in enumerate(task["units"][expected-1:group["last"]], 1):
                assert unit["file"] == group["file"]
                if "key" in group:
                    assert unit["ref"] == f'{group["key"]}{slot}'
            expected = group["last"] + 1
        assert expected == len(task["units"]) + 1
        short = any("point_ref" in p for p in task["points"])
        if short:
            assert [p["point_ref"] for p in task["points"]] == [
                "r" + str(i + 1) for i in range(len(task["points"]))]
        for row in result.get("results", []):
            point = next(p for p in task["points"] if p["id"] == row["point_id"])
            if short:
                row["point_ref"] = point["point_ref"]
                del row["point_id"]
            checks = row.pop("segment_checks", {})
            refs = row.pop("citations", [])
            if any("quote" in r or not 1 <= r["index"] < expected for r in refs):
                return "{}"
            all_ids = sorted(n for arr in checks.values() for n in arr)
            if all_ids != list(range(1, expected)):
                continue  # Deliberately invalid oracle row must still be rejected.
            if "key" in groups[0]:
                wanted = point.get("only_groups", [g["key"] for g in groups])
                row["checks"] = {}
                for g in groups:
                    if g["key"] not in wanted:
                        continue
                    labels = {}
                    for kind, code in (("support", "S"), ("uncertain", "U"), ("conflict", "C")):
                        ids = [n for n in checks[kind] if g["first"] <= n <= g["last"]]
                        for n in (ids[:1] if kind == "support" else ids):
                            labels[task["units"][n-1]["ref"]] = code
                    if short and labels:
                        row["checks"].update(labels)
                    else:
                        row["checks"][g["key"]] = labels or "N"
                assert sorted({key[0] for key in row["checks"]}) == sorted(wanted)
                continue
            row["unrelated"], row["evidence"] = [], []
            for g in groups:
                link = {"group": g["group"]}
                for k in ("support", "uncertain", "conflict"):
                    ids = [n for n in checks[k] if g["first"] <= n <= g["last"]]
                    if ids:
                        link[k] = ids if k == "conflict" else ids[:1]
                if len(link) == 1:
                    row["unrelated"].append(g["group"])
                else:
                    row["evidence"].append(link)
        if short:
            result["results"].reverse()
        return json.dumps(result, ensure_ascii=False)

    def strict_review(self, task):
        files = {f["ref"]: f["name"] for f in task["files"]}
        units = task["units"]
        if not task.get("batch_id") or [u["index"] for u in units] != list(range(1, len(units) + 1)):
            return "{}"
        name = files[units[0]["file"]].split(".")[0]
        trace = dict(points=[p["id"] for p in task["points"]],
                     units=[[files[u["file"]], hashlib.sha256(u["text"].encode()).hexdigest()] for u in units])
        if name.startswith("strict-section") and any(p["category"] == "timeline" for p in task["points"]):
            trace["groups"] = [[task["first_unit"] + g["first"] - 1, task["first_unit"] + g["last"] - 1]
                               for g in task["groups"]]
        if name.startswith("strict-grid-"):
            trace["contexts"] = [dict(row=u["table"]["row"], header=bool(u["table"].get("headers")),
                                     merged=bool(u["table"].get("merged")),
                                     symbols=len(u["table"].get("symbols", [])),
                                     scores=len(u["table"].get("scores", []))) for u in units if u.get("table")]
        self.strict_call(name, "verifying", trace)
        rows = []
        batch_id = task["batch_id"]
        for point in task["points"]:
            checks = dict(support=[], conflict=[], uncertain=[], unrelated=[])
            refs = []
            for unit in units:
                text = unit["text"]
                if "总结共巡检两次" in text or "明细仅巡检一次" in text or "☐正常  ☑异常" in text:
                    status = "conflict" if point["category"] == "contradiction" else "support"
                elif "末片签收" in text or "合同要求" in text:
                    status = "support"
                elif name.startswith("strict-section") and "合成时序明细" in text and point["category"] == "timeline":
                    status = "support"
                elif "日期待核" in text and point["category"] == "timeline":
                    status = "uncertain"
                else:
                    status = "unrelated"
                checks[status].append(unit["index"])
                if status != "unrelated":
                    refs.append(dict(index=unit["index"]))
            row = dict(point_id=point["id"], segment_checks=checks, citations=refs,
                       reason="核对本批登记记录。" if refs else "本批没有相关记录。")
            if point["category"] == "timeline" and any("日期待核" in u["text"] for u in units):
                with self.review_lock:
                    first = name not in self.point_faults
                    self.point_faults.add(name)
                if first:
                    scenario = name.split("-")[1]
                    if scenario == "ranges":
                        del row["segment_checks"]
                        row["other_checks"] = f"N{len(units)}"
                        for ref in refs:
                            ref["class"] = "U"
                    if scenario in ("missing", "auto"):
                        next(group for group in checks.values() if len(units) in group).remove(len(units))
                    if scenario == "duplicate":
                        checks["conflict"].append(1)
                    if scenario == "batch":
                        batch_id = "other-batch"
                    if scenario == "evidence":
                        refs[0]["index"] = len(units) + 1
            rows.append(row)
        return json.dumps(dict(batch_id=batch_id, results=rows), ensure_ascii=False)

    @staticmethod
    def fact_digest(facts):
        if isinstance(facts, dict):
            facts = json.dumps(facts, sort_keys=True, ensure_ascii=False)
        return hashlib.sha256(facts.encode()).hexdigest()

    def strict_synthesis_section(self, task):
        name = task["file_inventory"][0]["name"].split(".")[0]
        point, section, evidence = task["point"], task["section"], task["evidence"]
        if (not name.startswith("strict-section") or point["category"] != "timeline" or
                task["point_id"] != point["id"] or not task.get("review_id") or not evidence):
            return "{}"
        units = [e["unit"] for e in evidence]
        keys = [e["unit"] for e in evidence if any(marker in e["text"] for marker in STRICT_ANCHORS)]
        keys = keys or units[:1]
        facts = f"第{section}段共核对{len(units)}片，保留时序和履约记录供跨材料核对。"
        slot_reply = name.startswith(("strict-sectionrepair-", "strict-sectionfull-"))
        if task.get("facts_by_slot") and slot_reply:
            # Compare the actual independently bound unit/fact pairs in the
            # final request, including the reduced repair's remapped slots.
            facts = {str(u): f"原片{u}，时序与履约记录。" for u in keys}
        entry = dict(point=point["id"], section=section, keys=keys,
                     originals=[[e["unit"], hashlib.sha256(e["text"].encode()).hexdigest()] for e in evidence],
                     facts=self.fact_digest(facts))
        if name.startswith("strict-sectionrepair-"):
            entry["request_hash"] = hashlib.sha256(task["review_id"].encode()).hexdigest()
        attempt = self.strict_call(name, "sections", entry)
        if slot_reply:
            if task.get("facts_by_slot"):
                facts = {str(e["slot"]): facts[str(e["unit"])] for e in evidence if e["unit"] in keys}
            assert [e["slot"] for e in evidence] == list(range(1, len(units) + 1))
            checks = {str(e["slot"]): "K" if e["unit"] in keys else "R" for e in evidence}
            if name.startswith("strict-sectionrepair-") and section == 2 and attempt == 2:
                assert len(units) > 1 and units[-1] not in keys
                del checks[str(len(units))]
            return json.dumps(dict(point_id=point["id"], review_id=task["review_id"], section=section,
                                   facts=facts, checks=checks), ensure_ascii=False)
        checked = units.copy()
        if name.startswith("strict-sectiongap-") and section == 2 and attempt == 2:
            checked.pop()  # The first section must survive resuming this report.
        if name.startswith("strict-sectionrange-") and section == 1:
            checked[-1] = max(units) + 100000
        return json.dumps(dict(point_id=point["id"], review_id=task["review_id"], section=section,
                               checked_units=checked, facts=facts, key_units=keys,
                               conflict_units=[], uncertain_units=[]), ensure_ascii=False)

    def strict_synthesis(self, task):
        name = task["file_inventory"][0]["name"].split(".")[0]
        point = task["point"]
        category = point["category"]
        self.strict_call(name, "synthesizing", point["id"])
        if not task.get("review_id") or task["point_id"] != point["id"]:
            return "{}"
        if "origins" in task:
            assert len(task["origins"]) == len(task["evidence"])
            for e, origin in zip(task["evidence"], task["origins"]):
                unit, batch, start, position, uncertain = origin
                file = task["file_inventory"][e["file"] - 1]
                assert file["ref"] == e["file"] and uncertain in (0, 1)
                assert unit > 0 and batch > 0 and start >= 0 and "contract" not in e
                e.update(unit=unit, batch=batch, start=start, position=position,
                         uncertain=bool(uncertain), contract=file["contract"])
        for e in task["evidence"]:
            file = str(e["file"])
            if "text_prefix" in e:
                assert task["section_findings"] and not e["contract"] and "text" not in e
                e["text"] = e["text_prefix"] + task["shared_endings"][file]
            if "text_parts" in e:
                assert task["section_findings"] and not e["contract"] and "text" not in e
                clauses = task["shared_clauses"][file]
                assert all(type(p) is str or type(p) is int and 1 <= p <= len(clauses) for p in e["text_parts"])
                e["text"] = "".join(p if type(p) is str else clauses[p - 1] for p in e["text_parts"])
        if name.startswith("strict-matrix-"):
            files = {f["ref"]: f["name"] for f in task["file_inventory"]}
            self.strict_call(name, "direct", dict(point=point["id"], units=[
                [files[e["file"]], hashlib.sha256(e["text"].encode()).hexdigest()] for e in task["evidence"]]))
        # These four distinct originals must reach the SAME synthesis call.
        # Their first-stage summaries omit the middle of the long ledger.
        wanted = STRICT_ANCHORS
        if name.startswith("strict-section") and category == "timeline":
            sections = task.get("section_findings")
            if not isinstance(sections, list) or not sections:
                return "{}"
            direct = task["evidence"]
            if [e["index"] for e in direct] != list(range(1, len(direct) + 1)):
                return "{}"
            for section in sections:
                indexes = [e["index"] for e in direct if e["unit"] in section["units"]]
                if not indexes or section["citation_indices"] != indexes:
                    return "{}"
            for batch in task["batch_findings"]:
                assert [direct[i-1]["unit"] for i in batch["citation_indices"]] == batch["citation_units"]
            self.strict_call(name, "section_final", dict(
                point=point["id"],
                origins="origins" in task, shared_endings="shared_endings" in task,
                batch_citations=[u for b in task["batch_findings"] for u in b["citation_units"]],
                findings=[[s["section"], s["units"], self.fact_digest(s["facts"])]
                          for s in sections],
                direct=[[e["unit"], hashlib.sha256(e["text"].encode()).hexdigest()] for e in direct]))
        if name.startswith("strict-box"):
            wanted = ("总结共巡检两次且均正常", "☐正常  ☑异常", "末片签收", "合同要求")
        found = {}
        for e in task["evidence"]:
            for marker in wanted:
                if marker in e["text"] and e["contract"] == (marker == "合同要求"):
                    found[marker] = e["index"]
        if set(found) != set(wanted) or len(set(found.values())) != len(wanted):
            return "{}"
        verdict = {"contradiction": "fail", "completeness": "missing"}.get(category, "doubt")
        refs = [dict(index=found[k]) for k in wanted]
        if category == "contradiction":
            with self.review_lock:
                first = self.strict_calls[name]["synthesizing"].count(point["id"]) == 1
            if first and name.startswith("strict-synth-"):
                refs[0]["quote"] = "不存在的合成引文。"
            if first and name.startswith("strict-conflict-"):
                verdict = "pass"  # no explanation for resolving explicit conflicts
        return json.dumps(dict(review_id=task["review_id"], point_id=point["id"], verdict=verdict,
                               citations=refs, reason="合成跨材料核验。", suggestion="核实原始交付记录。",
                               reason_detail="总结两次与明细一次不符，已对照签收和合同要求。"), ensure_ascii=False)

    def full_review(self, task, tracked):
        file = task["file"]
        if tracked and file["name"].startswith("reconcile-"):
            self.count_reconciliation_call(file["name"], "reading")
        reviews = []
        for unit in task["units"]:
            text = unit["text"].strip()
            quote = text.splitlines()[-1][-20:]
            summary = "核对原文：" + quote
            if tracked:
                # Track the actual text, independent of the batch id assigned on retry.
                key = hashlib.sha256((file["name"] + "\n" + text).encode()).hexdigest()[:16]
                with self.review_lock:
                    attempt = self.review_calls.get(key, 0) + 1
                    self.review_calls[key] = attempt
                if "模拟漏审" in text and attempt == 1:
                    continue
                if text.startswith("空白回取："):
                    quote = text.split("：", 1)[1].split("。", 1)[0] + "。"
                    quote = quote.replace("   ", " ").replace("巡 检", "巡检").replace("12 34", "1234")
                kind = "合同" if file["contract"] else "材料"
                summary = f"{kind}第{attempt}次核验 {key}"
            reviews.append(dict(index=unit["index"], summary=summary, quote=quote))
            if unit.get("checkbox_count"):
                marks = text.replace("【复选框待核】", "◈")
                states = {"☑": "1", "√": "1", "☐": "0", "◈": "?"}
                receipt = "".join(states[c] for c in marks if c in states)
                if tracked and attempt == 1 and "模拟错框" in text:
                    receipt = receipt[::-1]
                reviews[-1]["selections"] = receipt
        return json.dumps(dict(batch_id=task["batch_id"], reviews=reviews), ensure_ascii=False)

    def segment_checks(self, task, model):
        facts = task["review_facts"]
        checks = dict(support=[], conflict=[], uncertain=[], unrelated=[])
        if not facts or [f.get("unit") for f in facts] != list(range(1, len(facts) + 1)):
            return {}
        evidence = {e["index"]: e for e in task["evidence"]}
        names = {f["ref"]: f["name"] for f in task["file_inventory"]}
        point = task["point"]
        for fact in facts:
            source = evidence[fact["index"]]
            text = source["text"]
            if source["file"] != fact["file"] or fact["quote"] not in text:
                return {}
            status = "uncertain"
            if model == "point-review-fixture":
                name = names[fact["file"]]
                key = hashlib.sha256((name + "\n" + text.strip()).encode()).hexdigest()[:16]
                # Prove the indexed evidence contains the same entire slice read in round one.
                if not fact["summary"].endswith(key):
                    return {}
                status = tuple(checks)[hashlib.sha256((point["id"] + text).encode()).digest()[0] % 4]
                if "XQ21" in text:
                    linked = {f["index"] for f in facts}
                    if (task["batches"] <= 1 or "XQ21" in fact["quote"] + fact["summary"] or
                            any("XQ21" in e["text"] for i, e in evidence.items() if i not in linked)):
                        return {}
                    status = "conflict"
                if point["category"] == "timeline" and "回执" in text:
                    with self.review_lock:
                        first = key not in self.point_faults
                        self.point_faults.add(key)
                    if first:
                        if "回执错批" in text:
                            task["batch_id"] = "another-batch"
                        if "回执漏号" in text:
                            continue
                        if "回执重号" in text:
                            checks["support"].append(fact["unit"])
                        if "回执越界" in text:
                            checks["support"].append(len(facts) + 1)
                        if "回执旧版" in text:
                            return None
            checks[status].append(fact["unit"])
        return checks

    def track_point_batch(self, task, response):
        name = task["file_inventory"][0]["name"]
        if name.startswith("reconcile-"):
            self.disagreement_batch(name, task, response)
            return
        if not name.startswith(("recover-", "citation-")):
            return
        # Keep counts across child reports even if the server changes batch ids.
        point, batch = task["point"], task["batch"]
        key = (name, point["id"], batch)
        with self.review_lock:
            attempt = self.point_calls.get(key, 0) + 1
            self.point_calls[key] = attempt
        response["reason"] = f"合成第{batch}/{task['batches']}批第{attempt}次。"
        if point["category"] == "timeline" and attempt == 1:
            if name.startswith("recover-") and batch == (task["batches"] + 1) // 2:
                response["segment_checks"]["support"].append(1)  # duplicate a required unit
            if name.startswith("citation-"):
                response["citations"][0]["quote"] = "不存在的模拟引文。"

    def disagreement_batch(self, name, task, response):
        category = task["point"]["category"]
        call = self.count_reconciliation_call(name, "verify-" + category)
        if category not in ("timeline", "contradiction"):
            return
        # Each batch has its own original source and explanation. An explicit
        # point rerun also produces different reasons from those of its parent.
        batch = task["batch"]
        facts = task["review_facts"]
        first = facts[0]["index"]
        source = next(e for e in task["evidence"] if e["index"] == first)
        quote = source["text"].split("。", 1)[0] + "。"
        conflict = category == "contradiction" and batch == task["batches"]
        units = [f["unit"] for f in facts]
        response.update(
            verdict="pass" if batch == 1 else "doubt",
            reason=f"第{batch}批第{call}次比对。", reason_detail=f"本批依据为{quote}",
            suggestion="" if batch == 1 else f"复查第{batch}批凭据。",
            citations=[dict(index=first, quote=quote)],
            segment_checks=dict(support=units[1:] if conflict else units, conflict=[1] if conflict else [],
                                uncertain=[], unrelated=[]))

    def reconcile(self, task):
        point = task["point"]
        evidence = task.get("evidence", [])
        if not task.get("review_id") or not evidence or [e["index"] for e in evidence] != list(range(1, len(evidence) + 1)):
            return "{}"
        name = evidence[0]["text"].split("：", 1)[0]
        if not name.startswith("reconcile-"):
            return "{}"
        category = point["category"]
        attempt = self.count_reconciliation_call(name, "reconcile-" + category)
        original = task["original_result"]
        # Let the test compare both the original judgement and all source
        # anchors with what reached this separate gateway request.
        anchors = [e["text"] for e in evidence if not e.get("conflict")]
        conflicts = [e["text"] for e in evidence if e.get("conflict")]
        if any(e["file"] != 1 or e["contract"] or not e.get("position") for e in evidence):
            return "{}"
        if bool(conflicts) != (category == "contradiction") or any(len(text) < 700 for text in conflicts):
            return "{}"
        links = [[b["batch"], b["verdict"], b["reason"], b["citation_indices"]]
                 for b in task.get("batch_findings", [])]
        proof = [original["verdict"], original["reason"], original["reason_detail"], anchors, links]
        digest = hashlib.sha256(json.dumps(proof).encode()).hexdigest()[:20]
        review_id = task["review_id"]
        if name.startswith("reconcile-fault-") and category == "contradiction" and attempt == 1:
            review_id = "wrong-review"
        clear = category == "timeline"
        return json.dumps(dict(
            review_id=review_id, point_id=point["id"], verdict="pass" if clear else "doubt",
            reason=f"第{attempt}次综合复核。", suggestion="" if clear else "核实不一致的记录。",
            reason_detail=("各批时间顺序一致，前次分歧源于分批取证。" if clear else "各批记录仍有冲突，保留待核。") + digest,
            citations=[dict(index=e["index"]) for e in evidence]), ensure_ascii=False)

    def do_POST(self):
        endpoint_only = self.path == "/v1/deployment/infer/"
        if not endpoint_only and self.path != "/v1/chat/completions":
            self.send_error(404)
            return
        body = json.loads(self.rfile.read(int(self.headers["content-length"])))
        if endpoint_only:
            auth = self.headers.get("Authorization", "").split()
            if len(auth) != 2 or auth[0] != "Bearer" or "model" in body:
                self.send_error(400)
                return
        last = body["messages"][-1]["content"]
        task = json.loads(last) if isinstance(last, str) and last.startswith("{") else {}
        if task.get("task") == "strict_synthesis" and isinstance(task["evidence"][0], list):
            expand_synthesis_ledger(task)
            if body.get("model") == "tail-comparison-fixture":
                assert len(task["evidence"]) == 62
                assert sum(e.get("uncertain", False) for e in task["evidence"]) == 60
        finish = None
        role_fixture = body.get("model") == "role-fixture"
        systems = [msg["content"] for msg in body["messages"] if msg["role"] == "system"]
        if role_fixture and (not isinstance(last, str) or not last.startswith("{")):
            expected = ["请用一个 ```json 代码块包裹完整 JSON 对象，以单独一行 ``` 结束。代码块外不输出解释或推理。"] if body.get("stream") else []
            if systems != expected:
                self.send_error(400)
                return
        if isinstance(last, list):
            status, text = "readable", "测试扫描页含设备清单，签名无法辨认。"
            content = json.dumps({"status": status, "text": text, "checkboxes": []}, ensure_ascii=False)
            if body.get("model") in ("vision-scan-fenced", "vision-scan-multiple"):
                if (body.get("stream") or any(k in body for k in ("stream_options", "extra_body", "timeout", "response_format"))
                        or body.get("max_tokens") != 2048
                        or not any(part.get("image_url", {}).get("url", "").startswith("data:image/png;base64,")
                                   for part in last)):
                    self.send_error(400)
                    return
                finish = "stop"
                page = json.dumps(dict(status="readable", text="TEST FILE 1", checkboxes=[]))
                if body["model"] == "vision-scan-fenced":
                    content = "```json\n" + page + "\n```"
                else:
                    content = page + '\n{"status":"unreadable","text":"","checkboxes":[]}'
            if body.get("model", "").startswith("vision-box-"):
                response = dict(status="readable", text="☐正常 ☑异常", checkboxes=[
                    dict(index=1, state="unchecked", label="正常"), dict(index=2, state="checked", label="异常")])
                mode = body["model"].split("-")[-1]
                if mode == "missing":
                    response.pop("checkboxes")
                elif mode == "invert":
                    response["checkboxes"][0]["state"] = "checked"
                elif mode == "empty":
                    response.update(text="正常 异常", checkboxes=[])
                elif mode == "unknown":
                    response["text"] = "☐正常 【复选框待核】异常"
                    response["checkboxes"][1]["state"] = "unknown"
                elif mode in ("confirm", "fixed", "fail", "mislabel", "combined"):
                    if body.get("stream"):
                        self.send_error(400)
                        return
                    image = base64.b64decode(last[1]["image_url"]["url"].split(",", 1)[1])
                    size = struct.unpack(">II", image[16:24])
                    # Only the synthetic PDF has these tiny trailing pages.
                    if size == (40, 40) or mode == "fail":
                        response = dict(status="unreadable", text="", checkboxes=[])
                    elif size == (40, 80):
                        response = dict(status="partial", text="只读到部分正文", checkboxes=[])
                    else:
                        unknown = mode in ("confirm", "combined")
                        response = dict(status="partial" if mode == "combined" else "readable", text="📝 巡检\n" + (
                            "【复选框待核】" if unknown else "☐") + "OK ☑Error", checkboxes=[
                                dict(index=1, state="unknown" if unknown else "unchecked",
                                     label="Error" if mode == "mislabel" else "OK"),
                                dict(index=2, state="checked", label="Error")])
                content = json.dumps(response, ensure_ascii=False)
            if body.get("model") in ("vision-page-fixture", "vision-page-recovered"):
                image = base64.b64decode(last[1]["image_url"]["url"].split(",", 1)[1])
                width, height = struct.unpack(">II", image[16:24])
                if body["model"] == "vision-page-recovered":
                    if width > height:
                        content = json.dumps({"status": "readable", "text": "保留下来的表头\n" + text,
                                              "checkboxes": []}, ensure_ascii=False)
                elif width > height:
                    content = json.dumps({"status": "partial", "text": "保留下来的表头", "checkboxes": []}, ensure_ascii=False)
                elif width == height:
                    content = "抱歉，无法识读本页"
        elif last.startswith("{") and task.get("task") == "full_text_review":
            if body.get("model") == "strict-review-fixture":
                name = task["file"]["name"].split(".")[0]
                attempt = self.strict_call(name, "reading", len(task["units"]))
                if name.startswith("strict-billing-") and attempt == 2:
                    self.send_error(402)
                    return
            content = self.full_review(task, body.get("model") in (
                "full-review-fixture", "point-review-fixture", "strict-review-fixture"))
        elif last.startswith("{") and task.get("task") in ("table_map", "score_review", "score_synthesis"):
            stage = task["task"]
            if stage == "table_map":
                label = next(iter((task.get("context_rows") or task["rows"])[0]["cells"].values()))
            else:
                label = task["file"].split(".")[0]
            if isinstance(label, str) and label.startswith("strict-grid-pay" + stage + "-"):
                with self.review_lock:
                    first = label not in self.billing_faults
                    self.billing_faults.add(label)
                if first:
                    self.send_error(402)
                    return
            content = self.table_fixture(task)
        elif last.startswith("{") and task.get("task") == "strict_review":
            label = task["files"][0]["name"].split(".")[0]
            if label.startswith("strict-paystrict_review-"):
                with self.review_lock:
                    first = label not in self.billing_faults
                    self.billing_faults.add(label)
                if first:
                    self.send_error(402)
                    return
            content = self.strict_review(task) if body.get("model") == "strict-review-fixture" else self.audit_windows(task, body.get("model"))
            content = self.grouped_reply(task, content)
        elif task.get("task") == "strict_synthesis_section" and body.get("model") == "strict-review-fixture":
            content = self.strict_synthesis_section(task)
        elif task.get("task") == "strict_synthesis_section" and body.get("model") == "point-review-fixture":
            # Long ungrouped documents can also require sections. Check each
            # piece against the independent reading pass before acknowledging it.
            files = {f["ref"]: f["name"] for f in task["file_inventory"]}
            evidence = task["evidence"]
            units = [e["unit"] for e in evidence]
            assert units and units == sorted(set(units))
            assert task["point"]["id"] == task["point_id"] and task["review_id"]
            with self.review_lock:
                for e in evidence:
                    key = hashlib.sha256((files[e["file"]] + "\n" + e["text"].strip()).encode()).hexdigest()[:16]
                    assert self.review_calls.get(key, 0) > 0
            keys = [e["unit"] for e in evidence if e.get("conflict") or e.get("uncertain")]
            content = json.dumps(dict(point_id=task["point_id"], review_id=task["review_id"],
                                      section=task["section"], checked_units=units, key_units=keys or units[:1],
                                      conflict_units=[], uncertain_units=[], facts=f"已逐项核对本段的{len(units)}个原片。"))
        elif task.get("task") == "strict_synthesis" and body.get("model") == "strict-review-fixture":
            label = task["file_inventory"][0]["name"].split(".")[0]
            if label.startswith("strict-paystrict_synthesis-"):
                with self.review_lock:
                    first = label not in self.billing_faults
                    self.billing_faults.add(label)
                if first:
                    self.send_error(402)
                    return
            content = self.strict_synthesis(task)
        elif last.startswith("{") and task.get("task") == "reconcile_disagreements":
            content = self.reconcile(task) if body.get("model") == "point-review-fixture" else "{}"
        elif body.get("model") == "contract-split-fixture":
            text = json.loads(body["messages"][1]["content"])["document"][0]["text"]
            key = hashlib.sha256(text.encode()).digest()
            with self.contract_lock:
                attempt = self.contract_calls.get(key, 0) + 1
                self.contract_calls[key] = attempt
            if "前半" in text and "后半" in text:
                # A parseable fragment must never be accepted as a complete extraction.
                finish, content = "length", '{"items":[]}'
            elif "后半" in text and attempt == 1:
                content = "invalid"
            else:
                quote = text[:2]
                content = json.dumps({"items": [dict(segment=1, title=quote, standard=quote, quote=quote,
                                                      difference=str(attempt), target=0, relation="new")]})
        elif body.get("model") == "contract-retry-fixture":
            text = json.loads(last)["document"][0]["text"]
            quote = text.split("。", 1)[0] + "。"
            key = hashlib.sha256(text.encode()).digest()
            with self.contract_lock:
                attempt = self.contract_calls.get(key, 0) + 1
                self.contract_calls[key] = attempt
            if text.startswith("第1组") and attempt == 1:
                content = ""
            elif text.startswith("持续空响应"):
                content = "  \n "
            else:
                content = json.dumps({"items": [dict(segment=1, title=quote, standard=quote, quote=quote,
                                                difference=str(attempt), target=0, relation="new")]})
        elif body.get("model") == "contract-fixture" and "document" in json.loads(last):
            task = json.loads(last)
            source = task["document"][0]["text"].strip()
            base = dict(segment=1, quote=source, standard=source, difference=hashlib.sha256(systems[0].encode()).hexdigest())
            content = json.dumps({"items": [
                dict(base, target=1, relation="covered", title="已有核验"),
                dict(base, target=1, relation="conflict", title="冲突核验"),
                dict(base, target=0, relation="new", title="新增核验"),
                dict(base, target=0, relation="new", title="失实引用", quote="未出现在输入中的虚构条款"),
            ]}, ensure_ascii=False)
        elif body.get("model") == "document-score-fixture":
            spans = task.get("tables", [])
            ok = any(v.get("table", {}).get("scores") and v["table"].get("headers") and
                     "样本二" in task["document"][v["offset"]:v["end"]] and v["table"].get("merged")
                     for v in spans)
            content = json.dumps(dict(conclusion="pass", summary="表格上下文有效" if ok else "仅正文",
                                      findings=[], suggestions=[]), ensure_ascii=False)
        elif body.get("model") == "document-fixture":
            content = json.dumps({"conclusion": "fail", "summary": "缺少签收凭证。", "findings": [
                {"issue": "缺少签收凭证。", "severity": "medium", "basis": "记录已注明。", "quote": "凭证缺失", "suggestion": "请提供留存凭证。"}
            ], "suggestions": []}, ensure_ascii=False)
        elif not last.startswith("{"):
            content = json.dumps({"ok": True})
        else:
            point = task["point"]
            if "origins" in task:
                assert task["task"] == "strict_synthesis"
                files = {f["ref"]: f["contract"] for f in task["file_inventory"]}
                assert len(task["origins"]) == len(task["evidence"])
                assert len({o[0] for o in task["origins"]}) == len(task["evidence"])
                for pos, (e, origin) in enumerate(zip(task["evidence"], task["origins"]), 1):
                    unit, batch, start, label, uncertain = origin
                    if "text_prefix" in e:
                        assert task["section_findings"] and not files[e["file"]]
                        text = e.pop("text_prefix") + task["shared_endings"][str(e["file"])]
                        name = task["file_inventory"][e["file"]-1]["name"]
                        key = hashlib.sha256((name + "\n" + text.strip()).encode()).hexdigest()[:16]
                        with self.review_lock:
                            assert self.review_calls.get(key, 0) > 0
                        e["text"] = text
                    assert unit > 0 and batch > 0 and start >= 0 and uncertain in (0, 1)
                    assert e["index"] == pos and "contract" not in e and e["text"]
                    e.update(unit=unit, batch=batch, start=start, position=label,
                             uncertain=bool(uncertain), contract=files[e["file"]])
                if body.get("model") == "tail-comparison-fixture":
                    assert len(task["evidence"]) == 62
                    assert sum(e.get("uncertain", False) for e in task["evidence"]) == 60
            delivery = next(p for p in task["evidence"] if not p["contract"])
            if body.get("model") == "slow-fixture":
                time.sleep(2)
            quote = delivery["text"].strip()[:32]
            if body.get("model") == "bad-quote":
                quote = "这个句子不在材料原文中。"
            reason = "测试网关仅验证证据链。"
            if role_fixture:
                prompt = systems[0] if len(systems) == 1 else ""
                _, _, after = prompt.partition("本次审核职责：\n")
                role, _, _ = after.partition("\n\n审核规则、适用阶段")
                if task.get("task") == "strict_synthesis":
                    role = prompt.partition("审核职责：")[2].partition("\n你负责按当前审核点")[0]
                reason = "职责摘要 " + hashlib.sha256(role.encode()).hexdigest()
            if body.get("model") == "guidance-fixture":
                reason = "网关收到的取证说明：" + point.get("evidence_guidance", "")
            verdict = "doubt"
            if body.get("model") == "one-sided-fixture" and point.get("category") == "contradiction":
                verdict, reason = "fail", "两份记录的巡检次数矛盾。"
            citations = [dict(index=delivery["index"], quote=quote)]
            detail = "各批次的原文已核对，需复核现场记录。"
            if body.get("model") == "tail-comparison-fixture" and task.get("task") == "strict_synthesis":
                refs = [e["index"] for e in task["evidence"] if "巡检两次" in e["text"] or "仅巡检一次" in e["text"]]
                if point["category"] == "contradiction" and len(refs) == 2 and len(task["batch_findings"]) > 1:
                    detail, citations = "末行一次与总计两次矛盾。", [dict(index=i) for i in refs]
            elif body.get("model") == "tail-comparison-fixture" and point["category"] == "contradiction":
                # Only detect the conflicting counts when both anchored facts reach the SAME request.
                refs = [f["index"] for f in task["review_facts"] if "巡检两次" in f["quote"] or "仅巡检一次" in f["quote"]]
                if len(refs) == 2 and task["batch"] == task["batches"] and task["batches"] > 1:
                    verdict, reason = "fail", "末行一次与总计两次矛盾。"
                    citations = [dict(index=i) for i in refs]
            if body.get("model") == "full-review-fixture":
                names = {f["ref"]: f["name"] for f in task["file_inventory"]}
                facts = sorted((names[f["file"]], f["summary"], f["quote"]) for f in task.get("review_facts", []))
                if task.get("task") == "strict_synthesis" and task["file_inventory"][0]["name"].startswith("summary-"):
                    facts = sorted(f for batch in task["batch_findings"] for f in json.loads(batch["reason"]))
                reason = "全文摘要 " + hashlib.sha256(json.dumps(facts).encode()).hexdigest()[:20]
                if point["category"] == "contradiction":
                    other = next((e for e in task["evidence"] if not e["contract"] and e["file"] != delivery["file"]), None)
                    if other:
                        verdict = "fail"
                        citations.append(dict(index=other["index"]))
            if body.get("model") == "point-review-fixture" and task.get("task") == "strict_synthesis":
                attempts = [b["reason"] for b in task["batch_findings"]]
                reason, detail = attempts[0], "\n".join(attempts[1:]) or "单批核对。"
                citations = [dict(index=delivery["index"])]
            response = dict(point_id=point["id"], verdict=verdict, reason=reason, suggestion="复核原文。", citations=citations)
            if task.get("task") == "strict_synthesis":
                response.update(review_id=task["review_id"], reason_detail=detail)
            if task.get("review_facts") and "unit" in task["review_facts"][0]:
                checks = self.segment_checks(task, body.get("model"))
                if checks is not None:
                    response["segment_checks"] = checks
                    response["batch_id"] = task.get("batch_id")
                    if checks and body.get("model") == "point-review-fixture":
                        self.track_point_batch(task, response)
            content = json.dumps(response, ensure_ascii=False)
        if body.get("stream"):
            if (body.get("extra_body") != {"enable_thinking": True} or
                    body.get("stream_options") != {"include_usage": True} or
                    body.get("timeout") != 600 or "temperature" in body or "response_format" in body or
                    [msg["role"] for msg in body["messages"]] != ["system", "user"]):
                self.send_error(400)
                return
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.end_headers()
            if content.strip():
                content = "```json\n" + content + "\n```"
            parts = [{"content": content[:12]}, {"content": content[12:]}]
            if content.strip():
                parts.insert(0, {"reasoning_content": "synthetic"})
            try:
                for part in parts:
                    event = json.dumps({"choices": [{"delta": part}]}, ensure_ascii=False).encode()
                    self.wfile.write(b"data: " + event + b"\n\n")
                end = {"choices": [{"delta": {}, "finish_reason": finish or "stop"}]}
                self.wfile.write(b"data: " + json.dumps(end).encode() + b"\n\n")
                self.wfile.write(b'data: {"choices":[],"usage":{"total_tokens":50}}\n\ndata: [DONE]\n\n')
            except (BrokenPipeError, ConnectionResetError):
                pass
            return
        choice = {"message": {"role": "assistant", "content": content}}
        if finish:
            choice["finish_reason"] = finish
        encoded = json.dumps({"choices": [choice]}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(encoded)))
        self.end_headers()
        try:
            self.wfile.write(encoded)
        except (BrokenPipeError, ConnectionResetError):
            pass


if __name__ == "__main__":
    ThreadingHTTPServer(("127.0.0.1", int(os.environ.get("AUDIT_FIXTURE_PORT", "18562"))), Handler).serve_forever()

