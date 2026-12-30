package tools

import (
	"encoding/json"
	"strconv"
	"strings"
)

// SubtaskRefs is a list of subtask references written by a model. Dependencies
// only refine the order of a plan, so a malformed reference is dropped rather
// than failing the plan that carries it. A JSON null leaves the list nil, which
// an operation reads as "not provided"; an empty array is non-nil.
type SubtaskRefs []int64

func (r *SubtaskRefs) UnmarshalJSON(data []byte) error {
	*r = nil
	text := strings.TrimSpace(string(data))
	if text == "null" {
		return nil
	}

	var wrapped string
	if json.Unmarshal(data, &wrapped) == nil {
		text = strings.TrimSpace(wrapped)
	}

	var items []json.RawMessage
	if json.Unmarshal([]byte(text), &items) != nil {
		for _, part := range strings.Split(text, ",") {
			items = append(items, json.RawMessage(part))
		}
	}

	refs := make(SubtaskRefs, 0, len(items))
	for _, item := range items {
		ref, err := strconv.ParseInt(strings.Trim(string(item), "\"' \t\r\n"), 10, 64)
		if err == nil && ref > 0 {
			refs = append(refs, ref)
		}
	}
	// Garbage is "not provided", so it cannot clear existing dependencies.
	if len(refs) > 0 || len(items) == 0 {
		*r = refs
	}
	return nil
}
