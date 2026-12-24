package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOfficeParserDiagnostics(t *testing.T) {
	tmp := t.TempDir()
	s := &Server{runtime: newRuntimeLog(t.TempDir()), python: "/bin/sh", parser: filepath.Join(tmp, "fixture.sh")}
	t.Setenv("AUDIT_LIBREOFFICE", "/private-tools/office bin/soffice")
	t.Setenv("AUDIT_OFFICE_TEST_PRIVATE", "private-data")
	script := `cat >/dev/null
test "$AUDIT_LIBREOFFICE" = "/private-tools/office bin/soffice" || exit 1
test -z "$AUDIT_OFFICE_TEST_PRIVATE" || exit 2
echo '{"version":1,"files":[{"name":"private-file.DOC","status":"parsed_with_warning","warnings":["旧版 Office 原解析失败，已用 LibreOffice 转换并读取正文，请核对版式和勾选项。"]},{"name":"private-file.xls","status":"failed","warnings":["旧版 Office 原解析未取得正文，LibreOffice 转换超时。","旧版 Office 原解析失败，private-detail"]}]}'`
	if err := os.WriteFile(s.parser, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.parseFile(context.Background(), "fixture", "private-file.zip", tmp, 0); err != nil {
		t.Fatal(err)
	}
	rows := readEvents(t, s.runtime)
	if len(rows) != 4 || strings.Contains(pack(rows), "private-") ||
		rows[1]["event"] != "parser.office_fallback" || rows[1]["reason"] != "reader_failed" ||
		rows[1]["format"] != "doc" || rows[1]["outcome"] != "recovered" || rows[1]["level"] != "info" ||
		rows[2]["reason"] != "empty_text" || rows[2]["format"] != "xls" || rows[2]["outcome"] != "timeout" ||
		rows[2]["level"] != "warn" || num(rows[2], "document_index", 0) != 2 ||
		rows[0]["parse_id"] == nil || rows[0]["parse_id"] != rows[2]["parse_id"] || rows[3]["reason"] != "file_failed" {
		t.Fatal("missing or unsafe office diagnostics")
	}
}

func TestLegacyOfficeReparseRetainsOnlySameOriginal(t *testing.T) {
	db := openTestDatabase(t, "AUDIT_APPROVAL_TEST_DSN")
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
	d := db.Begin()
	check(d)
	defer d.Rollback()
	u := tagTestUser(d)
	for _, ext := range []string{".doc", ".XLS", ".ppt"} {
		old, sha := uid(), digest([]byte(ext))
		op := makeOp(d, u.ID, u, "reparse", "重解析", M{"files": []M{{"status": "parsing"}}})
		op.Status = "running"
		check(d.Save(&op))
		file := createEntity(d, u.ID, "material", "", "fixture"+ext, M{"pending_operation_id": op.ID,
			"parse_status": "parsing", "char_count": 6, "parse_version_id": old, "sha256": sha})
		check(d.Create(&Parse{ID: old, MaterialID: file.ID, OwnerID: u.ID, Sha256: sha,
			Body: pack(M{"status": "parsed_with_warning", "warnings": []string{"previous"}})}))
		s := &Server{db: d}
		s.markStopped(d, op, "interrupted", "服务中断")
		after := unpack(entity(d, u.ID, "material", file.ID).Body)
		if after["parse_version_id"] != old || after["parse_status"] != "parsed_with_warning" ||
			after["pending_operation_id"] != nil || !has(stringsOf(after["warnings"]), "previous") {
			t.Fatalf("lost previous parse for %s", ext)
		}
		after["sha256"] = digest([]byte("new"))
		if retainUsableParse(d, file, after, str(after, "sha256")) || retainUsableParse(d, file, after, sha) {
			t.Fatalf("wrong version retained for %s", ext)
		}
	}
}
