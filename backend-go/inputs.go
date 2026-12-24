package main

// Arrays supplied by a client are validated before they are used for rule or
// material selection. Silently ignoring a malformed list changes audit scope.
func inputIDs(m M, k string) []string {
	v, present := m[k]
	if !present {
		return []string{}
	}
	a, ok := v.([]any)
	if !ok {
		invalid(k + " 必须为 ID 数组")
	}
	out := []string{}
	for _, item := range a {
		s, ok := item.(string)
		if !ok || s == "" || len(s) > 100 {
			invalid(k + " 包含无效 ID")
		}
		out = append(out, s)
	}
	return out
}
func inputSelections(m M) []M {
	v, ok := m["selections"]
	if !ok {
		return []M{}
	}
	list, ok := v.([]any)
	if !ok {
		invalid("selections 必须为列表")
	}
	out := []M{}
	for _, raw := range list {
		s, ok := raw.(map[string]any)
		if !ok {
			invalid("规则版本选择无效")
		}
		out = append(out, s)
	}
	return out
}
