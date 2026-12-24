package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func clockSample(rows ...string) (M, evidenceSet, M, M) {
	b, set, model := sharedFixture()
	p := M{"id": "p0", "builtin": "timeline", "code": "timeline", "title": "时间链", "standard": "检查材料覆盖期间、巡检和签署日期的先后顺序。"}
	b["inspection_clock_check"] = true
	b["points"] = []M{p}
	set.files[0]["name"] = "系统维护.doc"
	for i := range 48 {
		txt := "核对原件"
		if i < len(rows) {
			txt = rows[i]
		}
		set.passages[i].text = txt
		set.passages[i].seg["text"] = txt
		set.reviewFacts[i].original = set.passages[i]
		set.reviewFacts[i].source = set.passages[i]
		set.reviewFacts[i].summary = txt
	}
	return b, set, model, p
}

const visitClockTitle = "巡检服务记录评价表"
const visitClockRow = "服务时间 | 巡检时间：2026 年 1 月 15 日 9 时 08 分\n服务商工程师到达现场时间：2026 年 1 月 15 日 9 时 17 分\n服务商工程师离开现场时间：2026 年 1 月 15 日 18 时 30 分"

func TestSharedClockEvidence(t *testing.T) {
	for _, mode := range []string{"two", "same", "after", "date", "invalid", "seconds", "remote", "planned", "row", "other", "file", "original", "old-shared", "altered", "supplement", "unread", "unrelated", "duplicate", "wrong-day", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			r := visitClockRow
			yes := false
			switch mode {
			case "same":
				r = strings.Replace(r, "08 分", "17 分", 1)
			case "after":
				r = strings.Replace(r, "08 分", "25 分", 1)
			case "date":
				r = strings.Replace(r, "9 时 08 分", "", 1)
			case "invalid":
				r = strings.Replace(r, "9 时 08 分", "28 时 00 分", 1)
			case "remote":
				r = "本次远程巡检 | " + r
			case "planned":
				r = "计划巡检 | " + r
			case "cancelled":
				r += " | 本次巡检已取消"
			case "wrong-day":
				r = strings.Replace(r, "15 日 9 时 17", "14 日 9 时 17", 1)
			case "unrelated":
				r = strings.Replace(r, "巡检时间", "会议时间", 1)
			case "seconds":
				r = strings.ReplaceAll(strings.Replace(r, "9 时 08 分", "9:17:00", 1), "9 时 17 分", "9:17:30")
				yes = true
			case "two", "duplicate":
				yes = true
			}
			rows := []string{visitClockTitle, r}
			second := strings.ReplaceAll(strings.Replace(r, "08 分", "15 分", 1), "15 日", "28 日")
			if mode == "two" {
				rows = append(rows, visitClockTitle, second)
			}
			if mode == "duplicate" {
				rows = append(rows, visitClockTitle, r)
			}
			if mode == "row" || mode == "other" || mode == "file" {
				pieces := strings.Split(r, "\n")
				rows = []string{visitClockTitle, pieces[0], pieces[1]}
				if mode == "other" {
					rows[1] = pieces[0] + "\n" + visitClockTitle + "\n" + pieces[1]
					rows[2] = "已登记"
				}
			}
			b, set, m, p := clockSample(rows...)
			switch mode {
			case "old-shared":
				delete(b, "inspection_clock_check")
			case "original":
				delete(b, "shared_evidence_version")
			case "altered":
				p["standard"] = "仅核对签署日期"
			case "supplement":
				p["project_contract_point"] = true
			case "unread":
				set.files[0]["warnings"] = []string{"需复核"}
			case "file":
				set.passages[2].file = set.files[1]
			}
			plan, w, _ := sharedTestPlan(&Server{}, b, set, m)
			row := plan.explicitFinding(p, set)
			if !yes {
				if str(row, "diagnostic_code") == "inspection_clock_order" || strings.Contains(str(row, "reason_detail"), "早于到场") {
					t.Fatal("unbound same-day alert")
				}
				return
			}
			if str(row, "verdict") != "doubt" || str(row, "diagnostic_code") != "inspection_clock_order" || !flag(row, "synthesis_review_required") || plan.points["p0"].local != nil || len(w) == 0 {
				t.Fatal("same-day clocks lost, misclassified or semantic review skipped", row["diagnostic_code"], row["verdict"])
			}
			refs := maps(row["citations"])
			if mode == "two" && (!strings.Contains(str(row, "reason"), "2–9 分钟") || len(refs) != 4) {
				t.Fatal("missing intervals or direct anchors", row["reason"], len(refs))
			}
			if mode == "duplicate" && (len(refs) != 4 || strings.Contains(str(row, "reason"), "2 次巡检")) {
				t.Fatal("identical copies collapsed or counted as independent service")
			}
			if mode == "seconds" && !strings.Contains(str(row, "reason"), "30 秒") {
				t.Fatal("seconds truncated")
			}
			for _, ref := range refs {
				matches := 0
				for _, u := range set.passages {
					if str(u.seg, "id") == str(ref, "segment_id") && str(u.file, "id") == str(ref, "snapshot_file_id") && str(u.file, "parse_version_id") == str(ref, "parse_version_id") {
						span := []rune(u.text)[num(ref, "start", -1):num(ref, "end", -1)]
						if string(span) == str(ref, "quote") {
							matches++
						}
					}
				}
				if matches != 1 {
					t.Fatal("detached clock citation")
				}
			}
		})
	}
}

func TestSharedClockJudgment(t *testing.T) {
	for _, verdict := range []string{"pass", "fail", "incomplete", "doubt", "missing"} {
		t.Run(verdict, func(t *testing.T) {
			b, set, m, _ := clockSample(visitClockTitle, visitClockRow)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var packet M
				if json.NewDecoder(r.Body).Decode(&packet) != nil {
					t.Error("request invalid")
					return
				}
				messages := maps(packet["messages"])
				task := unpack(str(messages[len(messages)-1], "content"))
				if task["task"] != "strict_synthesis" || task["shared_evidence_version"] == nil {
					t.Error("unexpected fallback")
					return
				}
				checks := M{}
				var refs []int
				for _, g := range task["group_ranges"].([]any) {
					triplet := g.([]any)
					key, index := int(triplet[0].(float64)), int(triplet[1].(float64))
					checks[fmt.Sprint(key)] = fmt.Sprintf("S%d", index)
					refs = append(refs, index)
				}
				notes := make([]string, num(task, "expected_batches", 0))
				for i := range notes {
					notes[i] = "已核对本批原文。"
				}
				if verdict == "incomplete" {
					delete(checks, "1")
				}
				reply := M{"point_id": task["point_id"], "review_id": task["review_id"], "group_checks": checks, "batch_notes": notes, "citations": refs, "verdict": verdict, "reason": "独立核对签署日期。", "reason_detail": "签署日期核对说明。", "suggestion": "核实时间。"}
				json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": pack(reply)}, "finish_reason": "stop"}}})
			}))
			defer srv.Close()
			m["url"] = srv.URL
			rows := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner", b, set, m, "", strictExecution{pipeline: true, persist: func(_ string, project func(M)) bool { project(M{}); return true }})
			if len(rows) != 1 {
				t.Fatal("wrong row count")
			}
			row := rows[0]
			if verdict == "incomplete" {
				if pointFinished(row) || str(row, "strict_digest") != "" || strictComplete(object(object(b["coverage"])["rule_review"])) {
					t.Fatal("clock alert replaced missing model evidence")
				}
				return
			}
			want := verdict
			if verdict == "pass" {
				want = "doubt"
			}
			text := str(row, "reason") + str(row, "reason_detail")
			if row["verdict"] != want || !strings.Contains(text, "早于到场") || !flag(row, "synthesis_review_required") || !requiresGroupReview(b) || str(row, "strict_digest") == "" {
				t.Fatal("lost warning, stronger evidence or approval hold", row["verdict"], row["diagnostic_code"], row["synthesis_review_required"])
			}
			if verdict != "pass" && !strings.Contains(text, "签署日期") {
				t.Fatal("model evidence erased")
			}
		})
	}
}

func TestSharedClockContext(t *testing.T) {
	const check = "巡检时间：2026-01-15 09:08"
	const arrive = "到场时间：2026-01-15 09:17"
	for _, tc := range []struct {
		name, field, note string
		warn              bool
	}{
		{"plain", check + " " + arrive, "", true},
		{"wide", check + "　" + arrive, "", true},
		{"several", check + "   " + arrive, "", true},
		{"reverse", arrive + " | " + check, "", true},
		{"explicit-mode", check + "\n" + arrive, "巡检方式：自动采集", false},
		{"sample", check + "\n" + arrive, "下表仅供演示", false},
		{"by-system", check + "\n" + arrive, "本次巡检由系统自动执行", false},
		{"estimate-current", check + "\n" + arrive + " | 时间均为估计值", "", false},
		{"estimate-prior", check + "\n" + arrive, "以下时间均为估计值", false},
		{"last-suffix", check + " " + arrive + " PM", "", false},
		{"first-suffix", check + " PM " + arrive, "", false},
		{"other-data", check + " " + arrive, "自动备份已完成", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, set, m, p := clockSample(visitClockTitle, tc.note, tc.field)
			plan, _, _ := sharedTestPlan(&Server{}, b, set, m)
			alert := plan.explicitFinding(p, set)
			if flag(alert, "synthesis_review_required") != tc.warn || tc.warn && len(maps(alert["citations"])) != 1 {
				t.Fatal("incorrect clock pair or context")
			}
		})
	}
}

func TestSharedClockMethodsStayWithVisit(t *testing.T) {
	later := strings.ReplaceAll(visitClockRow, "15 日", "28 日")
	b, set, m, p := clockSample(visitClockTitle, "本次巡检由系统自动执行", visitClockRow, visitClockTitle, "本次为现场人工巡检", later)
	plan, _, _ := sharedTestPlan(&Server{}, b, set, m)
	row := plan.explicitFinding(p, set)
	refs := maps(row["citations"])
	if !flag(row, "synthesis_review_required") || len(refs) != 2 || !strings.Contains(str(row, "reason"), "1 处记录") {
		t.Fatal("clock method crossed visit boundary")
	}
	for _, ref := range refs {
		if str(ref, "segment_id") != str(set.passages[5].seg, "id") {
			t.Fatal("non-manual visit cited")
		}
	}
}

func TestSharedClockOnlySameVisit(t *testing.T) {
	const check = "巡检时间：2026-01-15 09:08"
	const arrive = "到场时间：2026-01-15 09:17"
	const both = check + "\n" + arrive
	for name, text := range map[string]string{
		"device":         "设备编号：A001 | " + check + "\n设备编号：B001 | " + arrive,
		"record":         "巡检记录编号：R012 | " + check + " | 巡检记录编号：R013 | " + arrive,
		"two-slots":      "第1次巡检 | " + check + "\n第2次巡检 | " + arrive,
		"repeated":       both + "\n" + both,
		"example":        "以下为示例\n" + both,
		"automatic":      "巡检方式：自动采集\n" + both,
		"cancel":         "记录已撤销\n" + both,
		"separate":       check + "\n新工单\n" + arrive,
		"numbered":       "1. " + check + "\n2. " + arrive,
		"am-pm":          check + " PM | " + arrive + " AM",
		"zones":          check + "Z | " + arrive + "+08:00",
		"offset":         check + " | " + arrive + "+01:00",
		"not-inspection": "巡检表 | 执行时间：2026-01-15 09:08 | " + arrive,
		"partial":        check + " 以后 | " + arrive,
	} {
		t.Run(name, func(t *testing.T) {
			b, set, m, p := clockSample(visitClockTitle, text)
			plan, _, _ := sharedTestPlan(&Server{}, b, set, m)
			row := plan.explicitFinding(p, set)
			if flag(row, "synthesis_review_required") || strings.Contains(str(row, "reason")+str(row, "reason_detail"), "早于到场") {
				t.Fatal("unverified event or time semantics")
			}
		})
	}
}

func TestSharedClockIncompleteWindows(t *testing.T) {
	for _, mode := range []string{"malformed", "paused", "malformed-with-dates", "paused-with-dates"} {
		t.Run(mode, func(t *testing.T) {
			var rows = []string{visitClockTitle, visitClockRow}
			dates := strings.HasSuffix(mode, "-with-dates")
			if dates {
				rows = append(rows, "开始日期：2026-01-20 结束日期：2026-01-10")
			}
			b, set, m, _ := clockSample(rows...)
			m["context_window"], m["max_tokens"] = 15000, 2000
			issue := ""
			if strings.HasPrefix(mode, "paused") {
				issue = "模型暂停"
				b["strict_retry"], b["resume_full_text"] = true, true
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if issue != "" {
					t.Error("called paused model")
				}
				json.NewEncoder(w).Encode(M{"choices": []M{{"message": M{"content": "{}"}, "finish_reason": "stop"}}})
			}))
			defer srv.Close()
			m["url"] = srv.URL
			results := (&Server{}).runStrictPlan(withAuditModelState(context.Background()), "owner", b, set, m, issue, strictExecution{pipeline: true, persist: func(_ string, project func(M)) bool { project(M{}); return true }})
			if len(results) != 1 {
				t.Fatal("missing point")
			}
			row := results[0]
			if pointFinished(row) || str(row, "diagnostic_code") != "strict_incomplete" || str(row, "strict_digest") != "" || strictComplete(object(object(b["coverage"])["rule_review"])) {
				t.Fatal("certified incomplete checks")
			}
			if !requiresGroupReview(b) || !flag(row, "synthesis_review_required") || !strings.Contains(str(row, "reason_detail"), "早于到场") || len(maps(row["citations"])) < 2 {
				t.Fatal("manual review lost on incomplete checks")
			}
			if dates && len(maps(row["citations"])) <= 2 {
				t.Fatal("other local finding discarded")
			}
		})
	}
}
