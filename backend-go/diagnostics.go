package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type traceKey struct{}
type traceInfo struct {
	request, operation, kind, stage, part string
	group, groups, page                   int
	fileIndex, documentIndex              int
	table                                 tableTrace
}

func traceOf(ctx context.Context) traceInfo {
	t, _ := ctx.Value(traceKey{}).(traceInfo)
	return t
}

func withTrace(ctx context.Context, t traceInfo) context.Context {
	return context.WithValue(ctx, traceKey{}, t)
}

func forTask(ctx context.Context, op Operation, b M) context.Context {
	return withTrace(ctx, traceInfo{request: str(b, "request_id"), operation: op.ID, kind: op.Type})
}

func atStage(ctx context.Context, stage string) context.Context {
	t := traceOf(ctx)
	t.stage = stage
	return withTrace(ctx, t)
}

var internalID = regexp.MustCompile("^[a-f0-9]{32}$")
var internalCode = regexp.MustCompile("^[a-z][a-z0-9_]{0,63}$")

// Callers supply only local constants, generated IDs, counters and timings.
// Never pass a request body, URL, header, model payload or an error string here.
func (s *Server) event(ctx context.Context, event, level string, fields M) {
	if s.runtime == nil {
		return
	}
	t := traceOf(ctx)
	if internalID.MatchString(t.request) {
		fields["request_id"] = t.request
	}
	if internalID.MatchString(t.operation) {
		fields["operation_id"] = t.operation
	}
	if internalCode.MatchString(t.kind) {
		fields["task_type"] = t.kind
	}
	if t.stage != "" {
		fields["stage"] = t.stage
	}
	if t.group > 0 {
		fields["group"] = t.group
		fields["groups"] = t.groups
	}
	if t.part != "" {
		fields["part"] = t.part
	}
	if t.page > 0 {
		fields["page"] = t.page
	}
	if t.fileIndex > 0 {
		fields["file_index"] = t.fileIndex
	}
	if t.documentIndex > 0 {
		fields["document_index"] = t.documentIndex
	}
	t.table.fields(fields)
	fields["event"], fields["level"] = event, level
	s.runtime.write(time.Now(), fields)
}

// A source location is useful even when the panic value or an SQL error
// contains contract text. Keep only the application frame, never its arguments.
func failureSite(cause any) M {
	fields := M{"error_type": fmt.Sprintf("%T", cause)}
	var pcs [32]uintptr
	n := runtime.Callers(2, pcs[:])
	frames := runtime.CallersFrames(pcs[:n])
	afterPanic := false
	for {
		f, more := frames.Next()
		if f.Function == "runtime.gopanic" {
			afterPanic = true
		}
		appFrame := strings.HasPrefix(f.Function, "main.") || strings.HasPrefix(f.Function, "material-audit.")
		if afterPanic && appFrame && filepath.Base(f.File) != "diagnostics.go" && filepath.Base(f.File) != "core.go" {
			fields["site"] = fmt.Sprintf("%s:%d", filepath.Base(f.File), f.Line)
			break
		}
		if !more {
			break
		}
	}
	return fields
}

// Names describe API operations, including background refreshes. No page text is collected.
var actions = map[string]string{
	"GET /api/health":                          "健康检查",
	"POST /api/auth/admin/login":               "管理员登录",
	"POST /api/auth/login":                     "登录",
	"POST /api/auth/logout":                    "退出登录",
	"GET /api/auth/me":                         "查询当前用户",
	"PUT /api/auth/me":                         "修改个人信息",
	"GET /api/auth/mode":                       "查询登录方式",
	"GET /api/auth/password-challenge":         "请求登录校验",
	"GET /api/admin/users":                     "查询成员",
	"POST /api/admin/users":                    "新增成员",
	"PUT /api/admin/users/:id":                 "编辑成员",
	"POST /api/admin/users/:id/reset-password": "重置成员密码",
	"POST /api/admin/users/import":             "导入人员",
	"GET /api/admin/users/import/template":     "下载成员导入模板",
	"GET /api/workbench":                       "查询工作台",
	"GET /api/ai-tasks":                        "查询 AI 任务",

	"GET /api/folders":                                     "查询资料目录",
	"POST /api/folders":                                    "新建资料目录",
	"GET /api/folders/:id":                                 "查看资料目录",
	"PUT /api/folders/:id":                                 "修改资料目录",
	"DELETE /api/folders/:id":                              "删除资料目录",
	"GET /api/materials":                                   "查询资料列表",
	"GET /api/materials/:id":                               "查看资料",
	"PUT /api/materials/:id":                               "修改资料",
	"DELETE /api/materials/:id":                            "删除资料",
	"GET /api/materials/:id/checkbox-review":               "查询复选框疑点",
	"GET /api/materials/:id/checkbox-review/:item/preview": "预览复选框原件局部",
	"PUT /api/materials/:id/checkbox-review/:item":         "复核复选框",
	"POST /api/materials/:id/checkbox-review/retry":        "重新识读复选框疑点",
	"PUT /api/materials/:id/blank-pages/:page":             "复核空白页",
	"GET /api/materials/:id/download":                      "下载资料原件",
	"POST /api/materials/:id/pages/:page/reparse":          "重新识读单页",
	"POST /api/materials/:id/reparse":                      "重新解析",
	"GET /api/materials/:id/text":                          "查看资料原文",
	"POST /api/materials/adopt-suggestions":                "采纳资料建议",
	"POST /api/materials/upload":                           "上传资料",

	"GET /api/tags":                       "查询组件标签",
	"POST /api/tags":                      "创建组件标签",
	"GET /api/tags/:id":                   "查看组件标签",
	"PUT /api/tags/:id":                   "修改组件标签",
	"DELETE /api/tags/:id":                "删除或停用组件标签",
	"GET /api/rule-versions":              "查询规则版本列表",
	"POST /api/rule-versions":             "创建规则版本",
	"GET /api/rule-versions/:id":          "查看规则版本",
	"PUT /api/rule-versions/:id":          "修改规则版本",
	"DELETE /api/rule-versions/:id":       "删除规则版本",
	"POST /api/rule-versions/:id/disable": "停用规则版本",
	"GET /api/rule-versions/:id/points":   "查询审核点",
	"POST /api/rule-versions/:id/points":  "新增审核点",
	"POST /api/rule-versions/:id/publish": "发布规则",
	"PUT /api/points/:id":                 "修改审核点",
	"DELETE /api/points/:id":              "删除审核点",
	"POST /api/rules/import":              "导入规则",
	"GET /api/rules/import/template":      "下载规则导入模板",
	"GET /api/rules/mandatory":            "查询通用必审项",
	"GET /api/audit-roles":                "查询审核角色",
	"POST /api/audit-roles":               "保存审核角色",

	"GET /api/contract-rule-templates":              "查询提取模板",
	"POST /api/contract-rule-templates":             "创建提取模板",
	"PUT /api/contract-rule-templates/:id":          "编辑提取模板",
	"DELETE /api/contract-rule-templates/:id":       "删除提取模板",
	"POST /api/contract-rule-templates/:id/restore": "恢复默认提取模板",
	"GET /api/contract-rules":                       "查询合同规则目录",
	"POST /api/contract-rules":                      "生成合同规则",
	"GET /api/contract-rules/:id":                   "查看合同规则草稿",
	"POST /api/contract-rules/:id/confirm":          "确认合同规则",
	"GET /api/contract-rules/:id/original":          "下载草稿合同原件",
	"POST /api/contract-rules/:id/transfer":         "转入规则草稿",

	"POST /api/audits":                             "执行审核",
	"GET /api/audits/:id":                          "查看审核报告",
	"POST /api/audits/:id/cancel":                  "取消审核",
	"GET /api/audits/:id/lineage":                  "查看审核历史",
	"GET /api/audits/:id/progress":                 "查询审核进度",
	"POST /api/audits/:id/reaudit":                 "补充复核",
	"POST /api/audits/:id/resume":                  "继续审核剩余项",
	"POST /api/audits/:id/retry":                   "重试审核",
	"GET /api/audits/:id/snapshots/:file/download": "下载审核快照原件",
	"GET /api/audits/:id/snapshots/:file/text":     "查看审核快照原文",
	"POST /api/audits/recommend":                   "推荐规则",
	"GET /api/records":                             "查询记录",
	"GET /api/records/:id":                         "查看记录详情",
	"DELETE /api/records/:id":                      "移入回收站",
	"DELETE /api/records/:id/purge":                "永久删除记录",
	"POST /api/records/:id/restore":                "恢复记录",

	"GET /api/document-center/attachments/:id/download":     "下载项目附件",
	"GET /api/document-center/documents":                    "查询文档列表",
	"POST /api/document-center/documents":                   "上传文档",
	"GET /api/document-center/documents/:id":                "查看文档",
	"PUT /api/document-center/documents/:id":                "修改文档",
	"DELETE /api/document-center/documents/:id":             "删除文档",
	"POST /api/document-center/documents/:id/reviews":       "文档审核",
	"POST /api/document-center/documents/link":              "关联文档",
	"POST /api/document-center/items/:id/attachments":       "添加项目附件",
	"GET /api/document-center/projects":                     "查询项目列表",
	"POST /api/document-center/projects":                    "新建项目",
	"GET /api/document-center/projects/:id":                 "查看项目",
	"PUT /api/document-center/projects/:id":                 "修改项目",
	"GET /api/document-center/projects/:id/records":         "查询项目记录",
	"POST /api/document-center/projects/:id/records":        "新增项目记录",
	"PUT /api/document-center/projects/:id/records/:record": "修改项目记录",
	"PATCH /api/document-center/projects/:id/status":        "修改项目状态",
	"GET /api/document-center/records/:id":                  "查看项目记录",
	"POST /api/document-center/records/:id/items":           "新增记录条目",
	"PUT /api/document-center/records/:id/items/:item":      "修改记录条目",
	"GET /api/document-center/reviews/:id":                  "查看文档审核报告",
	"GET /api/document-center/reviews/:id/download":         "下载文档审核原件",
	"GET /api/document-center/reviews/:id/text":             "查看文档审核原文",

	"GET /api/approval-admin/managers":            "查询项目经理",
	"GET /api/approval-admin/projects":            "查询项目指派列表",
	"GET /api/approval-projects":                  "查询审批项目",
	"PUT /api/approval-projects/:id/assignment":   "指派项目经理",
	"GET /api/approval-projects/:id/exceptions":   "查询项目异常",
	"GET /api/approval-source/:kind/:id":          "查询可送审内容",
	"POST /api/approval-source/:kind/:id":         "发起送审",
	"GET /api/approvals":                          "查询审批列表",
	"GET /api/approvals/:id":                      "查看审批详情",
	"POST /api/approvals/:id/action":              "处理审批",
	"GET /api/approvals/:id/files/:file/download": "下载审批原件",
	"GET /api/approvals/:id/files/:file/text":     "查看审批原文",

	"GET /api/models":        "查询模型列表",
	"POST /api/models":       "新增模型",
	"GET /api/models/:id":    "查看模型",
	"PUT /api/models/:id":    "保存模型",
	"DELETE /api/models/:id": "删除模型",
	"POST /api/models/test":  "测试模型",

	"GET /api/storage/stats":            "查询存储空间统计",
	"GET /api/storage/summary":          "查询存储空间概览",
	"POST /api/storage/cleanup/preview": "预览存储清理",
	"POST /api/storage/cleanup/execute": "执行存储清理",
	"POST /api/storage/cleanup/commit":  "确认存储清理",
}

func (s *Server) logRequest(c *gin.Context) {
	start := time.Now()
	t := traceInfo{request: uid()}
	ctx := withTrace(c.Request.Context(), t)
	c.Request = c.Request.WithContext(ctx)
	c.Header("X-Request-ID", t.request)
	c.Header("X-Content-Type-Options", "nosniff")
	method, route := c.Request.Method, c.FullPath()
	if !has([]string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "HEAD"}, method) {
		method = "OTHER"
	}
	fields := M{"route": route, "method": method}
	if label := actions[method+" "+route]; label != "" {
		fields["action"] = label
	}
	isAPI := strings.HasPrefix(route, "/api/") || strings.HasPrefix(c.Request.URL.Path, "/api/")
	if isAPI && method != "GET" && method != "HEAD" {
		// A caller-supplied hint is never the request, operation or actor ID.
		if id := c.GetHeader("X-Audit-Action-ID"); internalID.MatchString(id) {
			fields["client_action_id"] = id
		}
		s.event(ctx, "http.start", "info", merge(M{}, fields))
	}
	defer func() {
		if cause := recover(); cause != nil {
			p, ok := cause.(problem)
			merge(fields, failureSite(cause))
			if !ok {
				p = problem{500, "internal_error", "服务端处理失败", nil}
			}
			if internalCode.MatchString(p.code) {
				fields["error_code"] = p.code
			}
			c.AbortWithStatusJSON(p.status, M{"code": p.code, "message": p.message, "details": p.details})
		}
		status := c.Writer.Status()
		if status < 400 && (!isAPI || route == "/api/health") {
			return
		}
		if actor, ok := c.Get("actor"); ok {
			if u, ok := actor.(User); ok && internalID.MatchString(u.ID) {
				fields["actor_id"] = u.ID
			}
		}
		t.operation = c.GetString("operation_id")
		if decision := c.GetString("approval_action"); decision != "" {
			fields["approval_action"] = decision
		}
		fields["status"] = status
		fields["duration_ms"] = time.Since(start).Milliseconds()
		if c.GetBool("reused_operation") {
			fields["reused_operation"] = true
		}
		level := "info"
		if status >= 500 {
			level = "error"
		} else if status >= 400 {
			level = "warn"
		}
		if ctx.Err() != nil {
			fields["request_cancelled"] = true
		}
		s.event(withTrace(ctx, t), "http.request", level, fields)
	}()
	c.Next()
}

func (s *Server) taskResult(event string, op Operation, b M) {
	level := "info"
	switch op.Status {
	case "failed":
		level = "error"
	case "partial_success", "interrupted", "cancelled":
		level = "warn"
	}
	fields := M{"status": op.Status, "elapsed_ms": num(b, "elapsed_ms", 0), "model_retries": num(b, "model_retries", 0)}
	for _, key := range []string{"done", "total", "done_points", "total_points", "percent", "checked_batches",
		"reviewed_segments", "total_segments", "reviewed_files", "total_files", "table_done", "table_total"} {
		if b[key] != nil {
			fields[key] = num(b, key, 0)
		}
	}
	for _, key := range []string{"checkbox_state", "coverage_state", "rule_review_state", "table_state", "synthesis_state"} {
		if state := str(b, key); has([]string{"complete", "incomplete", "pending", "legacy", "running", "partial", "failed", "screening", "unverified"}, state) {
			fields[key] = state
		}
	}
	if flag(b, "reading_failed") {
		fields["reading_failed"] = true
	}
	if op.Type == "upload" || op.Type == "reparse" {
		files := maps(b["files"])
		failed := 0
		for _, file := range files {
			if str(file, "status") == "failed" {
				failed++
			}
		}
		fields["files"], fields["failed_files"] = len(files), failed
	}
	if internalID.MatchString(op.AuditID) {
		fields["audit_id"] = op.AuditID
	}
	s.event(forTask(context.Background(), op, b), event, level, fields)
}

var errOtherGroup = errors.New("another contract group failed")
