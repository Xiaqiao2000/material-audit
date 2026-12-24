package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type M = map[string]any
type Server struct {
	runtime                  *runtimeLog
	directory                directoryAuthenticator
	sharedWorkspace          bool
	legacyReviewForNewAudits bool
	trustedIngress           []netip.Prefix
	loginLimits              loginLimiter
	passwordBoxes            passwordChallenges
	allowHTTP                bool
	emergencyUser            string
	fileMu                   sync.RWMutex
	contractFacts            contractFactCache
	ledgerMu                 sync.Mutex
	contractLedgers          *contractLedgerCache
	fileBatchEnabled         bool
	modelActivity            sync.Map // operation ID -> *modelActivity
	parseProgress            sync.Map // operation ID -> parseProgress, only while the worker is running
	db                       *gorm.DB
	storage, python, parser  string
	key                      []byte
	fileLimit, expanded      int64
	uploadLimit              int64
	entries, depth           int
}
type User struct {
	ID, Username, DisplayName, PasswordHash, Role, Status, AuthSource string
	CreatedAt                                                         time.Time
}
type Session struct {
	TokenHash             string `gorm:"primaryKey"`
	UserID, AuthMethod    string
	ExpiresAt, AbsoluteAt time.Time
	Revoked               bool
}
type Entity struct {
	ID, OwnerID, Kind, ParentID, Name, Body string
	CreatedAt, UpdatedAt                    time.Time
}
type Parse struct {
	ID, OwnerID, MaterialID, Sha256, Body string
	CreatedAt                             time.Time
}
type Operation struct {
	ID, OwnerID, Type, Title, Status, AuditID, ParentID, Body string
	CreatedAt, UpdatedAt                                      time.Time
	DeletedAt                                                 *time.Time
}
type Audit struct {
	ID, OwnerID, OperationID, ParentID, Body string
	CreatedAt                                time.Time
}
type Submission struct{ OwnerID, Scope, RequestKey, Digest, AuditID, OperationID string }

func (User) TableName() string       { return "ma_users" }
func (Session) TableName() string    { return "ma_sessions" }
func (Entity) TableName() string     { return "ma_entities" }
func (Parse) TableName() string      { return "ma_parses" }
func (Operation) TableName() string  { return "ma_operations" }
func (Audit) TableName() string      { return "ma_audits" }
func (Submission) TableName() string { return "ma_submissions" }

type problem struct {
	status        int
	code, message string
	details       M
}

func (p problem) Error() string               { return p.message }
func reject(status int, code, message string) { panic(problem{status, code, message, nil}) }
func invalid(msg string)                      { reject(422, "invalid_input", msg) }
func conflict(msg string)                     { reject(409, "conflict", msg) }
func absent()                                 { reject(404, "not_found", "记录不存在或不可访问") }
func must(e error) {
	if e != nil {
		if errors.Is(e, gorm.ErrRecordNotFound) {
			absent()
		}
		panic(e)
	}
}
func check(db *gorm.DB)      { must(db.Error) }
func uid() string            { b := make([]byte, 16); _, e := rand.Read(b); must(e); return hex.EncodeToString(b) }
func digest(v []byte) string { h := sha256.Sum256(v); return hex.EncodeToString(h[:]) }
func pack(v any) string      { b, e := json.Marshal(v); must(e); return string(b) }

func packedStringSize(s string) (bytes, runes int) {
	bytes, runes = 2, 2
	for i := 0; i < len(s); {
		b := s[i]
		if b < utf8.RuneSelf {
			if b >= 0x20 && b != '\\' && b != '"' && b != '<' && b != '>' && b != '&' {
				bytes++
				runes++
			} else if b == '\\' || b == '"' || b == '\n' || b == '\r' || b == '\t' || b == '\b' || b == '\f' {
				bytes += 2
				runes += 2
			} else {
				bytes += 6
				runes += 6
			}
			i++
			continue
		}
		r, sz := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && sz == 1 {
			// encoding/json escapes each invalid UTF-8 byte as \ufffd (6 ASCII bytes/runes).
			bytes += 6
			runes += 6
			i++
			continue
		}
		if r == '\u2028' || r == '\u2029' {
			// encoding/json escapes U+2028 and U+2029 as \u2028 / \u2029.
			bytes += 6
			runes += 6
			i += sz
			continue
		}
		bytes += sz
		runes++
		i += sz
	}
	return bytes, runes
}

func packedInt64Size(n int64) int {
	if n == 0 {
		return 1
	}
	count := 0
	var u uint64
	if n < 0 {
		count = 1
		u = uint64(-n)
	} else {
		u = uint64(n)
	}
	for u > 0 {
		count++
		u /= 10
	}
	return count
}

func packedUint64Size(u uint64) int {
	if u == 0 {
		return 1
	}
	count := 0
	for u > 0 {
		count++
		u /= 10
	}
	return count
}

func packedFloat64Size(f float64) (int, bool) {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false
	}
	abs := math.Abs(f)
	if abs != 0 && (abs < 1e-6 || abs >= 1e21) {
		return 0, false
	}
	var buf [64]byte
	b := strconv.AppendFloat(buf[:0], f, 'f', -1, 64)
	return len(b), true
}

func packedMapSize(x M) (bytes, runes int) {
	if x == nil {
		return 4, 4
	}
	n := len(x)
	if n == 0 {
		return 2, 2
	}
	bytes, runes = 2+n-1, 2+n-1
	for k, val := range x {
		kb, kr := packedStringSize(k)
		vb, vr := packedSize(val)
		bytes += kb + 1 + vb
		runes += kr + 1 + vr
	}
	return bytes, runes
}

func packedStringSliceSize(x []string) (bytes, runes int) {
	if x == nil {
		return 4, 4
	}
	n := len(x)
	if n == 0 {
		return 2, 2
	}
	bytes, runes = 2+n-1, 2+n-1
	for _, elem := range x {
		eb, er := packedStringSize(elem)
		bytes += eb
		runes += er
	}
	return bytes, runes
}

func packedAnySliceSize(x []any) (bytes, runes int) {
	if x == nil {
		return 4, 4
	}
	n := len(x)
	if n == 0 {
		return 2, 2
	}
	bytes, runes = 2+n-1, 2+n-1
	for _, elem := range x {
		eb, er := packedSize(elem)
		bytes += eb
		runes += er
	}
	return bytes, runes
}

func packedIntSliceSize(x []int) int {
	if x == nil {
		return 4
	}
	n := len(x)
	if n == 0 {
		return 2
	}
	total := 2 + n - 1
	for _, elem := range x {
		total += packedInt64Size(int64(elem))
	}
	return total
}

// packedSize computes the exact byte length and UTF-8 rune count of pack(v)
// with zero heap allocations for standard JSON map/slice/primitive trees.
func packedSize(v any) (bytes, runes int) {
	switch x := v.(type) {
	case nil:
		return 4, 4
	case bool:
		if x {
			return 4, 4
		}
		return 5, 5
	case string:
		return packedStringSize(x)
	case int:
		n := packedInt64Size(int64(x))
		return n, n
	case int64:
		n := packedInt64Size(x)
		return n, n
	case int32:
		n := packedInt64Size(int64(x))
		return n, n
	case uint:
		n := packedUint64Size(uint64(x))
		return n, n
	case uint64:
		n := packedUint64Size(x)
		return n, n
	case float64:
		if n, ok := packedFloat64Size(x); ok {
			return n, n
		}
	case M:
		return packedMapSize(x)
	case map[string][]string:
		if x == nil {
			return 4, 4
		}
		n := len(x)
		if n == 0 {
			return 2, 2
		}
		bytes, runes = 2+n-1, 2+n-1
		for k, val := range x {
			kb, kr := packedStringSize(k)
			vb, vr := packedStringSliceSize(val)
			bytes += kb + 1 + vb
			runes += kr + 1 + vr
		}
		return bytes, runes
	case map[string]string:
		if x == nil {
			return 4, 4
		}
		n := len(x)
		if n == 0 {
			return 2, 2
		}
		bytes, runes = 2+n-1, 2+n-1
		for k, val := range x {
			kb, kr := packedStringSize(k)
			vb, vr := packedStringSize(val)
			bytes += kb + 1 + vb
			runes += kr + 1 + vr
		}
		return bytes, runes
	case map[string]int:
		if x == nil {
			return 4, 4
		}
		n := len(x)
		if n == 0 {
			return 2, 2
		}
		bytes, runes = 2+n-1, 2+n-1
		for k, val := range x {
			kb, kr := packedStringSize(k)
			vn := packedInt64Size(int64(val))
			bytes += kb + 1 + vn
			runes += kr + 1 + vn
		}
		return bytes, runes
	case map[string]bool:
		if x == nil {
			return 4, 4
		}
		n := len(x)
		if n == 0 {
			return 2, 2
		}
		bytes, runes = 2+n-1, 2+n-1
		for k, val := range x {
			kb, kr := packedStringSize(k)
			vn := 5
			if val {
				vn = 4
			}
			bytes += kb + 1 + vn
			runes += kr + 1 + vn
		}
		return bytes, runes
	case []M:
		if x == nil {
			return 4, 4
		}
		n := len(x)
		if n == 0 {
			return 2, 2
		}
		bytes, runes = 2+n-1, 2+n-1
		for _, elem := range x {
			eb, er := packedMapSize(elem)
			bytes += eb
			runes += er
		}
		return bytes, runes
	case []any:
		return packedAnySliceSize(x)
	case [][]any:
		if x == nil {
			return 4, 4
		}
		n := len(x)
		if n == 0 {
			return 2, 2
		}
		bytes, runes = 2+n-1, 2+n-1
		for _, elem := range x {
			eb, er := packedAnySliceSize(elem)
			bytes += eb
			runes += er
		}
		return bytes, runes
	case []string:
		return packedStringSliceSize(x)
	case []int:
		total := packedIntSliceSize(x)
		return total, total
	case [][]int:
		if x == nil {
			return 4, 4
		}
		n := len(x)
		if n == 0 {
			return 2, 2
		}
		total := 2 + n - 1
		for _, elem := range x {
			total += packedIntSliceSize(elem)
		}
		return total, total
	case [][3]int:
		if x == nil {
			return 4, 4
		}
		n := len(x)
		if n == 0 {
			return 2, 2
		}
		total := 2 + n - 1
		for _, elem := range x {
			total += 4 + packedInt64Size(int64(elem[0])) + packedInt64Size(int64(elem[1])) + packedInt64Size(int64(elem[2]))
		}
		return total, total
	case [3]int:
		total := 4 + packedInt64Size(int64(x[0])) + packedInt64Size(int64(x[1])) + packedInt64Size(int64(x[2]))
		return total, total
	case [2]int:
		total := 3 + packedInt64Size(int64(x[0])) + packedInt64Size(int64(x[1]))
		return total, total
	}
	s := pack(v)
	return len(s), utf8.RuneCountInString(s)
}

func packedRuneCount(v any) int {
	_, runes := packedSize(v)
	return runes
}

func packedByteCount(v any) int {
	bytes, _ := packedSize(v)
	return bytes
}
func unpack(b string) M {
	m := M{}
	if b != "" {
		must(json.Unmarshal([]byte(b), &m))
	}
	return m
}
func str(m M, k string) string { v, _ := m[k].(string); return v }
func flag(m M, k string) bool  { v, _ := m[k].(bool); return v }
func num(m M, k string, fallback int) int {
	switch n := m[k].(type) {
	case float64:
		if n == math.Trunc(n) {
			return int(n)
		}
	case int:
		return n
	case int64:
		return int(n)
	}
	return fallback
}
func maps(v any) []M {
	r := []M{}
	switch a := v.(type) {
	case []M:
		return a
	case []any:
		for _, v := range a {
			if m, ok := v.(map[string]any); ok {
				r = append(r, m)
			}
		}
	}
	return r
}
func stringsOf(v any) []string {
	r := []string{}
	switch a := v.(type) {
	case []string:
		return a
	case []any:
		for _, v := range a {
			if s, ok := v.(string); ok {
				r = append(r, s)
			}
		}
	}
	return r
}
func intsOf(v any) []int {
	r := []int{}
	switch a := v.(type) {
	case []int:
		return a
	case []any:
		for _, item := range a {
			switch n := item.(type) {
			case float64:
				if !math.IsInf(n, 0) && n == math.Trunc(n) {
					r = append(r, int(n))
				}
			case int:
				r = append(r, n)
			case int64:
				r = append(r, int(n))
			}
		}
	}
	return r
}
func has(a []string, s string) bool {
	for _, v := range a {
		if v == s {
			return true
		}
	}
	return false
}
func pick(m M, keys ...string) M {
	r := M{}
	for _, k := range keys {
		if v, ok := m[k]; ok {
			r[k] = v
		}
	}
	return r
}
func merge(m, n M) M {
	for k, v := range n {
		m[k] = v
	}
	return m
}
func required(m M, k string) string {
	v := strings.TrimSpace(str(m, k))
	if v == "" || len([]rune(v)) > 255 {
		invalid("请填写有效的 " + k)
	}
	return v
}
func read(c *gin.Context) M {
	m := M{}
	if c.Request.ContentLength == 0 {
		return m
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 2<<20)
	if e := c.ShouldBindJSON(&m); e != nil || m == nil {
		invalid("JSON 请求内容无效")
	}
	return m
}
func ok(c *gin.Context, data any) {
	code := c.GetInt("http_status")
	if code == 0 {
		code = 200
	}
	c.JSON(code, M{"code": 0, "message": "ok", "data": data})
}
func who(c *gin.Context) User { return c.MustGet("actor").(User) }
func lockedUser(db *gorm.DB, id string) User {
	var u User
	check(db.Clauses(clause.Locking{Strength: "UPDATE"}).First(&u, "id=?", id))
	// MySQL may match aliases under a case- or accent-insensitive collation.
	// Permission checks and JSON references require the actual identifier.
	if u.ID != id {
		absent()
	}
	return u
}

// Multi-account mutations acquire the same user-row locks in stable order.
// A manager may also own a report being processed by another manager.
func txUsers(db *gorm.DB, ids []string, f func(*gorm.DB, map[string]User)) {
	ids = unique(ids)
	sort.Strings(ids)
	must(db.Transaction(func(d *gorm.DB) error {
		users := map[string]User{}
		for _, id := range ids {
			users[id] = lockedUser(d, id)
		}
		f(d, users)
		return nil
	}))
}
func tx(db *gorm.DB, owner string, f func(*gorm.DB)) {
	must(db.Transaction(func(d *gorm.DB) error { lockedUser(d, owner); f(d); return nil }))
}
func entity(db *gorm.DB, o, k, id string) Entity {
	var e Entity
	check(db.Where("owner_id=? AND kind=? AND id=?", o, k, id).First(&e))
	if e.ID != id {
		absent()
	}
	return e
}
func entities(db *gorm.DB, o, k string) []Entity {
	a := []Entity{}
	check(db.Where("owner_id=? AND kind=?", o, k).Order("created_at DESC,id").Find(&a))
	return a
}
func createEntity(db *gorm.DB, o, k, p, n string, b M) Entity {
	if len([]rune(n)) > 255 {
		invalid("名称超出 255 字符")
	}
	e := Entity{ID: uid(), OwnerID: o, Kind: k, ParentID: p, Name: n, Body: pack(b)}
	check(db.Create(&e))
	return e
}
func updateEntity(db *gorm.DB, e *Entity, b M) {
	if len([]rune(e.Name)) > 255 {
		invalid("名称超出 255 字符")
	}
	e.Body = pack(b)
	check(db.Save(e))
}
func view(e Entity) M {
	return merge(unpack(e.Body), M{"id": e.ID, "name": e.Name, "created_at": e.CreatedAt, "updated_at": e.UpdatedAt})
}
func pageParams(c *gin.Context) (int, int) {
	p, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
	n, _ := strconv.Atoi(c.DefaultQuery("page_size", "30"))
	if p < 1 || p > 10000000 || n < 1 || n > 100 {
		invalid("分页参数无效")
	}
	return p, n
}

func listPage(c *gin.Context, a []M) M {
	p, n := pageParams(c)
	i := min((p-1)*n, len(a))
	return M{"items": a[i:min(i+n, len(a))], "total": len(a), "page": p, "page_size": n}
}
func matches(s, q string) bool { return strings.Contains(strings.ToLower(s), strings.ToLower(q)) }
func dateMatch(t time.Time, c *gin.Context) bool {
	for _, key := range []string{"from", "to"} {
		value := c.Query(key)
		if value == "" {
			continue
		}
		var edge time.Time
		var err error
		if len(value) == 10 {
			edge, err = time.Parse("2006-01-02", value)
			if key == "to" {
				edge = edge.AddDate(0, 0, 1).Add(-time.Nanosecond)
			}
		} else {
			edge, err = time.Parse(time.RFC3339Nano, value)
		}
		if err != nil {
			invalid("时间筛选格式无效")
		}
		if key == "from" && t.Before(edge) || key == "to" && t.After(edge) {
			return false
		}
	}
	return true
}
func operation(db *gorm.DB, o, id string) Operation {
	var op Operation
	check(db.Where("owner_id=? AND id=?", o, id).First(&op))
	return op
}
func truncateTitle(title string) string {
	chars := []rune(title)
	if len(chars) > 255 {
		return string(chars[:254]) + "…"
	}
	return title
}
func makeRequestOp(c *gin.Context, db *gorm.DB, o, kind, title string, b M) Operation {
	b["request_id"] = traceOf(c.Request.Context()).request
	op := makeOp(db, o, who(c), kind, title, b)
	c.Set("operation_id", op.ID)
	return op
}

func makeOp(db *gorm.DB, o string, actor User, kind, title string, b M) Operation {
	b["actor"] = actorSnapshot(actor)
	op := Operation{ID: uid(), OwnerID: o, Type: kind, Title: truncateTitle(title), Status: "queued", Body: pack(b)}
	check(db.Create(&op))
	return op
}
func active(s string) bool { return s == "queued" || s == "running" }
func byID(a []M) map[string]M {
	m := map[string]M{}
	for _, v := range a {
		m[str(v, "id")] = v
	}
	return m
}
func unique(a []string) []string {
	r := []string{}
	seen := map[string]bool{}
	for _, v := range a {
		if !seen[v] {
			r = append(r, v)
			seen[v] = true
		}
	}
	return r
}
func sortedKeys(m map[string]bool) []string {
	a := []string{}
	for k := range m {
		a = append(a, k)
	}
	sort.Strings(a)
	return a
}

// ledgerCache returns the server's bounded contract ledger cache, initializing
// it lazily so tests constructing &Server{} directly never nil-panic.
func (s *Server) ledgerCache() *contractLedgerCache {
	if s == nil {
		return newContractLedgerCache()
	}
	s.ledgerMu.Lock()
	defer s.ledgerMu.Unlock()
	if s.contractLedgers == nil {
		s.contractLedgers = newContractLedgerCache()
	}
	return s.contractLedgers
}

// auditProtocol consolidates the snapshot protocol/capability flags computed
// from an audit body so callers do not drift across scattered version checks.
type auditProtocol struct {
	ReviewVersion   int
	Unified         bool
	Grouped         bool
	Indexed         bool
	Ten             bool
	Compact         bool
	GroupLabels     bool
	Layered         bool
	SharedEvidence  bool
	FileBatch       bool
	InspectionClock bool
	StrictFullText  bool
	FastFullText    bool
}

func auditProtocolFlags(b M) auditProtocol {
	version := num(b, "review_version", 0)
	compact := version == compactReviewVersion
	ten := version == sharedReviewVersion || compact
	indexed := version == indexedReviewVersion || ten
	grouped := version == groupReviewVersion || indexed
	unified := version == unifiedReviewVersion || grouped
	groupLabels := flag(b, "group_labels")
	layered := compact && groupLabels && flag(b, "layered_synthesis")
	shared := layered && num(b, "shared_evidence_version", 0) == sharedEvidenceVersion
	return auditProtocol{
		ReviewVersion:   version,
		Unified:         unified,
		Grouped:         grouped,
		Indexed:         indexed,
		Ten:             ten,
		Compact:         compact,
		GroupLabels:     groupLabels,
		Layered:         layered,
		SharedEvidence:  shared,
		FileBatch:       shared && num(b, "file_batch_version", 0) == fileBatchVersion,
		InspectionClock: shared && flag(b, "inspection_clock_check"),
		StrictFullText:  flag(b, "strict_full_text"),
		FastFullText:    flag(b, "fast_full_text"),
	}
}

func (p auditProtocol) usesPointSynthesis() bool {
	return p.Unified || p.StrictFullText
}

// buildFileInventoryWithRefs constructs the canonical 1-based file inventory
// along with a file-ID -> ref lookup map shared across review windows,
// synthesis payloads, and file-batch plans.
func buildFileInventoryWithRefs(files, contracts []M) ([]M, map[string]int) {
	out := make([]M, 0, len(files)+len(contracts))
	refs := make(map[string]int, len(files)+len(contracts))
	for role, group := range [][]M{files, contracts} {
		rows := inventory(group)
		for j, f := range group {
			ref := len(out) + 1
			refs[str(f, "id")] = ref
			row := rows[j]
			row["ref"], row["contract"] = ref, role == 1
			out = append(out, row)
		}
	}
	return out, refs
}

// buildFileInventory constructs the canonical 1-based file inventory shared
// across review windows, synthesis payloads, and file-batch plans.
func buildFileInventory(files, contracts []M) []M {
	out, _ := buildFileInventoryWithRefs(files, contracts)
	return out
}

func appendCoordInt(dst []byte, ref M, k string) []byte {
	v, ok := ref[k]
	if !ok || v == nil {
		return dst
	}
	switch n := v.(type) {
	case int:
		return strconv.AppendInt(dst, int64(n), 10)
	case int64:
		return strconv.AppendInt(dst, n, 10)
	case float64:
		if !math.IsInf(n, 0) && n == math.Trunc(n) {
			return strconv.AppendInt(dst, int64(n), 10)
		}
		return strconv.AppendFloat(dst, n, 'g', -1, 64)
	case string:
		dst = append(dst, "s:"...)
		return append(dst, n...)
	default:
		return append(dst, pack(v)...)
	}
}

// citationCoordKey builds a zero-JSON canonical key for a citation's source
// coordinates (snapshot_file_id, segment_id, start, end).
func citationCoordKey(ref M) string {
	if ref == nil {
		return ""
	}
	fid, sid := str(ref, "snapshot_file_id"), str(ref, "segment_id")
	var stack [128]byte
	buf := stack[:0]
	if need := len(fid) + len(sid) + 32; need > len(stack) {
		buf = make([]byte, 0, need)
	}
	buf = append(buf, fid...)
	buf = append(buf, 0)
	buf = append(buf, sid...)
	buf = append(buf, 0)
	buf = appendCoordInt(buf, ref, "start")
	buf = append(buf, 0)
	buf = appendCoordInt(buf, ref, "end")
	return string(buf)
}

// indexCitations appends non-nil citations from add that are not already in
// existing (keyed by citationCoordKey) and returns the updated slice along with
// the deduplicated 1-based positions of add's entries in the resulting slice.
func indexCitations(existing, add []M) ([]M, []int) {
	refs := existing
	positions := make(map[string]int, len(existing)+len(add))
	for i, ref := range refs {
		if ref == nil {
			continue
		}
		k := citationCoordKey(ref)
		if positions[k] == 0 {
			positions[k] = i + 1
		}
	}
	used := make(map[int]bool, len(add))
	indices := make([]int, 0, len(add))
	for _, ref := range add {
		if ref == nil {
			continue
		}
		k := citationCoordKey(ref)
		pos := positions[k]
		if pos == 0 {
			refs = append(refs, ref)
			pos = len(refs)
			positions[k] = pos
		}
		if !used[pos] {
			used[pos] = true
			indices = append(indices, pos)
		}
	}
	return refs, indices
}

// dedupCitationList deduplicates citation maps by canonical source coordinates
// (snapshot_file_id, segment_id, start, end) while preserving first-seen order.
func dedupCitationList(items []M) []M {
	if len(items) == 0 {
		return []M{}
	}
	out, _ := indexCitations(make([]M, 0, len(items)), items)
	return out
}
