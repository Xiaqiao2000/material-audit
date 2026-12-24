package main

import (
	"encoding/json"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRemovedOriginalPreviewRoutes(t *testing.T) {
	h := (&Server{}).router()
	for _, path := range []string{
		"/api/materials/file/preview?revision_id=previous",
		"/api/approvals/report/files/file/preview",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept", "text/html")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var body M
		if w.Code != http.StatusNotFound || json.Unmarshal(w.Body.Bytes(), &body) != nil || str(body, "code") != "not_found" {
			t.Errorf("GET %s returned HTTP %d, expected a JSON API 404", path, w.Code)
		}
	}
}

func TestOriginalDownloadIsAnAttachment(t *testing.T) {
	const name = "验收材料.pdf"
	const original = "%PDF-1.7\n"
	s := &Server{storage: t.TempDir(), fileLimit: 1024}
	owner := uid()
	sha, _ := s.storeBlob(owner, strings.NewReader(original))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/download", nil)
	s.download(c, owner, name, sha)
	disposition, params, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
	if err != nil || disposition != "attachment" || params["filename"] != name {
		t.Fatal("original must retain its download filename and attachment disposition")
	}
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/octet-stream" || w.Body.String() != original {
		t.Fatal("original download changed the content or media type")
	}
}
