package domain

import "strings"

var linkFields = map[string][]string{
	"okr.assigned":        {"objective_id"},
	"okr.updated":         {"objective_id"},
	"key_result.assigned": {"objective_id", "key_result_id"},
	"comment.added":       {"objective_id", "comment_id"},
	"review.requested":    {"review_id"},
}

// VisibleMetadata projects legacy rows onto the current set of complete links.
func VisibleMetadata(kind string, fields map[string]string) map[string]string {
	out := make(map[string]string)
	for _, name := range linkFields[kind] {
		value := fields[name]
		if strings.TrimSpace(value) == "" || !bounded(value, 512) {
			return map[string]string{}
		}
		out[name] = value
	}
	return out
}

func (n Notification) ValidateLink() error {
	if len(n.Metadata) > 0 && len(VisibleMetadata(n.Type, n.Metadata)) != len(n.Metadata) {
		return Fields{"metadata": "Supply only the complete set of nonblank IDs for this notification type, or omit metadata."}
	}
	return nil
}
