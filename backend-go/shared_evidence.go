package main

import (
	"strings"
	"sync"
	"unicode/utf8"
)

const sharedEvidenceVersion = 1

func sharedEvidenceReview(b M) bool {
	return layeredReview(b) && num(b, "shared_evidence_version", 0) == sharedEvidenceVersion
}

const (
	contractFactCacheMaxBytes      = 16 << 20 // 16 MiB total cache budget
	contractFactCacheMaxEntryBytes = 4 << 20  // 4 MiB per-contract entry cap
	contractFactBytesPerItem       = 32       // sizeof(sourceFact) on 64-bit
	contractFactBytesPerUnit       = 24       // sizeof([]sourceFact) slice header
)

// Only rule-independent locations are cached, never source strings, delivery
// evidence, model receipts, relevance or verdicts. A restart empties the cache.
type contractFactCache struct {
	mu            sync.Mutex
	maxBytes      int
	maxEntryBytes int
	usedBytes     int
	recent        []contractFactEntry
}

type contractFactEntry struct {
	key   string
	bytes int
	facts [][]sourceFact // immutable slices indexed relative to this contract
}

func contractFactEntryBytes(key string, facts [][]sourceFact) int {
	size := 64 + len(key) + len(facts)*contractFactBytesPerUnit
	for _, f := range facts {
		size += len(f) * contractFactBytesPerItem
	}
	return size
}

func (c *contractFactCache) get(key string) [][]sourceFact {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, e := range c.recent {
		if key == e.key {
			copy(c.recent[1:i+1], c.recent[:i])
			c.recent[0] = e
			return e.facts
		}
	}
	return nil
}

func (c *contractFactCache) put(key string, facts [][]sourceFact) {
	if key == "" {
		return
	}
	size := contractFactEntryBytes(key, facts)
	c.mu.Lock()
	defer c.mu.Unlock()
	maxTotal := c.maxBytes
	if maxTotal <= 0 {
		maxTotal = contractFactCacheMaxBytes
	}
	maxEntry := c.maxEntryBytes
	if maxEntry <= 0 {
		maxEntry = contractFactCacheMaxEntryBytes
	}
	if size > maxEntry || size > maxTotal {
		return
	}
	for i, e := range c.recent {
		if key == e.key {
			copy(c.recent[1:i+1], c.recent[:i])
			c.recent[0] = e
			return
		}
	}
	for len(c.recent) > 0 && c.usedBytes+size > maxTotal {
		evicted := c.recent[len(c.recent)-1]
		c.recent = c.recent[:len(c.recent)-1]
		c.usedBytes -= evicted.bytes
	}
	c.recent = append(c.recent, contractFactEntry{})
	copy(c.recent[1:], c.recent)
	c.recent[0] = contractFactEntry{key: key, bytes: size, facts: facts}
	c.usedBytes += size
}

// Recompute from the current, checked original. Absolute unit and file
// numbers are intentionally excluded: they change with the other deliveries.
func contractKey(owner string, units []indexedSource) string {
	if owner == "" || len(units) == 0 {
		return ""
	}
	f := units[0].fact.original.file
	if str(f, "id") == "" || str(f, "sha256") == "" || str(f, "parse_version_id") == "" {
		return ""
	}
	parts := make([]string, len(units))
	for i, u := range units {
		p := u.fact.original
		if !p.contract || u.pending || str(p.file, "id") != str(f, "id") || str(p.file, "sha256") != str(f, "sha256") || str(p.file, "parse_version_id") != str(f, "parse_version_id") {
			return ""
		}
		answers, bound := p.seg["_table_answers"].(tableAnswers)
		// tableAnswers has unexported fields. Hash them explicitly so a
		// revised interpretation of a legend invalidates the same bytes.
		parts[i] = digest([]byte(pack([]any{p.start, p.text, pick(p.seg, "id", "locator_type", "locator_label", "locator_meta"), pick(u.payload, "table", "selection_columns", "checkbox_pending"), bound, answers.boxes, answers.examples})))
	}
	return digest([]byte(pack([]any{sharedEvidenceVersion, owner, pick(f, "id", "sha256", "revision_id", "parse_version_id", "warnings", "checkbox_state", "checkbox_review"), parts})))
}

// scopeSegment verifies every split and its terminal offset. Check the
// original inventory too, so a wholly absent middle segment cannot vanish
// between two perfectly valid receipts.
func completeSharedSources(set evidenceSet, scope scopeIndex) bool {
	facts := set.reviewFacts
	if set.index == nil || len(facts) == 0 || len(set.index.units) != len(facts) || len(scope.missing) != len(facts) || missingOriginal(set, scope) || !structuredDossier(set) {
		return false
	}
	type address struct {
		file, parse, seg string
		contract         bool
	}
	pos := func(p passage) address {
		return address{str(p.file, "id"), str(p.file, "parse_version_id"), str(p.seg, "id"), p.contract}
	}
	expected := map[address]string{}
	for _, p := range set.passages {
		if p.start != 0 || strings.TrimSpace(str(p.seg, "text")) == "" {
			continue
		}
		k := pos(p)
		if _, duplicate := expected[k]; duplicate || k.file == "" || k.parse == "" || k.seg == "" {
			return false
		}
		expected[k] = str(p.seg, "text")
	}
	for i := 0; i < len(facts); {
		p := facts[i].original
		doc := scope.files[str(p.file, "id")]
		if doc == nil || doc.manual || doc.contract != p.contract {
			return false
		}
		k := pos(p)
		text, n, ok := scopeSegment(facts[i:])
		if !ok || text == "" || text != expected[k] {
			return false
		}
		delete(expected, k)
		for j := i; j < i+n; j++ {
			u := set.index.units[j]
			if scope.missing[j] || u.pending || u.fact != &facts[j] || u.file <= 0 || facts[j].offset != j || strings.TrimSpace(facts[j].summary) == "" || pos(facts[j].original) != k {
				return false
			}
		}
		i += n
	}
	return len(expected) == 0
}

type sharedLocations struct {
	kinds []string // ordered unique kinds for each unit
	// Preserve clause offsets for exact comparison of timing and identifiers.
	// No repeated copies of contract text or shared semantic answers.
	anchors map[string][][3]int
	info    M
}

func (s *Server) locateSharedFacts(owner string, set evidenceSet) *sharedLocations {
	units := set.index.units
	loc := &sharedLocations{kinds: make([]string, len(units)), anchors: map[string][][3]int{}}
	contracts, reused, count := 0, 0, 0
	for i := 0; i < len(units); {
		j := i + 1
		for j < len(units) && units[j].file == units[i].file {
			j++
		}
		var key string
		var facts [][]sourceFact
		if units[i].fact.original.contract {
			contracts += j - i
			key = contractKey(owner, units[i:j])
			if key != "" {
				facts = s.contractFacts.get(key)
			}
		}
		hit := facts != nil
		if !hit {
			facts = make([][]sourceFact, j-i)
			for k := range facts {
				facts[k] = extractSourceFacts(units[i+k].fact.original)
			}
		}
		if len(facts) != j-i {
			return nil
		}
		for k, list := range facts {
			end := utf8.RuneCountInString(units[i+k].fact.original.text)
			for _, f := range list {
				if f.Start < 0 || f.Start >= f.End || f.End > end || len(f.Kind) != 1 {
					return nil
				}
				if f.Kind == "F" || f.Kind == "I" {
					loc.anchors[f.Kind] = append(loc.anchors[f.Kind], [3]int{i + k + 1, f.Start, f.End})
				}
				count++
				if !strings.Contains(loc.kinds[i+k], f.Kind) {
					loc.kinds[i+k] += f.Kind
				}
			}
		}
		if hit {
			reused += j - i
		} else if key != "" {
			s.contractFacts.put(key, facts)
		}
		i = j
	}
	loc.info = M{"contract_units": contracts, "reused_contract_units": reused, "delivery_units": len(units) - contracts, "fact_count": count, "direct_points": 0}
	return loc
}

func (l *sharedLocations) byKind() map[string][]int {
	out := map[string][]int{}
	for i, kinds := range l.kinds {
		for _, k := range kinds {
			out[string(k)] = append(out[string(k)], i+1)
		}
	}
	return out
}
