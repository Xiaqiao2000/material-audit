package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

const workbookLimit = 2 << 20

// Run the same offline Python environment as document parsing. The workbook
// stays in memory and the process gets neither service credentials nor a DSN.
func (s *Server) workbook(c *gin.Context, script, action string, data []byte) []byte {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.python, filepath.Join(filepath.Dir(s.parser), script), action, s.authMode())
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "PYTHONUTF8=1", "PYTHONDONTWRITEBYTECODE=1"}
	cmd.Stdin = bytes.NewReader(data)
	out := &capped{limit: 4 << 20}
	cmd.Stdout = out
	if cmd.Run() != nil {
		reject(503, "workbook_unavailable", "表格处理服务不可用，请检查解析环境")
	}
	return out.Bytes()
}

func (s *Server) workbookRows(c *gin.Context, script string, fields ...string) ([]M, string) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, workbookLimit+(64<<10))
	if c.Request.ParseMultipartForm(workbookLimit+(64<<10)) != nil {
		invalid("请上传不超过 2 MiB 的 .xlsx 文件")
	}
	form := c.Request.MultipartForm
	defer form.RemoveAll()
	for name := range form.Value {
		if !has(fields, name) || len(form.Value[name]) != 1 {
			invalid("仅接收表格和指定的确认信息，不接收密码或重复参数")
		}
	}
	files := form.File["file"]
	if len(form.File) != 1 || len(files) != 1 || !strings.EqualFold(filepath.Ext(files[0].Filename), ".xlsx") || files[0].Size > workbookLimit {
		invalid("请上传一份不超过 2 MiB 的 .xlsx 文件")
	}
	f, err := files[0].Open()
	must(err)
	defer f.Close()
	data, err := io.ReadAll(f)
	must(err)
	var input struct {
		Rows  []M
		Error string
	}
	must(json.Unmarshal(s.workbook(c, script, "read", data), &input))
	if input.Error != "" {
		invalid(input.Error)
	}
	return input.Rows, digest(data)
}

func (s *Server) importKey(domain, actor, fileHash, expires string, plan M) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(pack([]any{domain, actor, s.authMode(), fileHash, expires, plan})))
	return expires + "." + hex.EncodeToString(mac.Sum(nil))
}

func (s *Server) issueImportKey(domain, actor, fileHash string, plan M) string {
	expires := strconv.FormatInt(time.Now().Add(15*time.Minute).Unix(), 10)
	return s.importKey(domain, actor, fileHash, expires, plan)
}

func (s *Server) validImportKey(key, domain, actor, fileHash string, plan M) bool {
	expires, _, _ := strings.Cut(key, ".")
	end, err := strconv.ParseInt(expires, 10, 64)
	return err == nil && end > time.Now().Unix() && num(plan, "errors", 0) == 0 &&
		hmac.Equal([]byte(key), []byte(s.importKey(domain, actor, fileHash, expires, plan)))
}
