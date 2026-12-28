package domain

import (
	"maps"
	"testing"
)

func TestMetadataPolicy(t *testing.T) {
	for kind, ids := range map[string]map[string]string{
		"okr.assigned":        {"objective_id": "1"},
		"okr.updated":         {"objective_id": "1"},
		"key_result.assigned": {"objective_id": "1", "key_result_id": "2"},
		"comment.added":       {"objective_id": "1", "comment_id": "3"},
		"review.requested":    {"review_id": "4"},
		"unlisted":            {},
	} {
		t.Run(kind, func(t *testing.T) {
			for _, fields := range []map[string]string{nil, {}, ids} {
				n := Notification{Type: kind, Metadata: fields}
				if n.ValidateLink() != nil || !maps.Equal(VisibleMetadata(kind, fields), fields) {
					t.Fatal("rejected valid link")
				}
			}
			extra := maps.Clone(ids)
			extra["internal"] = "private"
			if (Notification{Type: kind, Metadata: extra}).ValidateLink() == nil || !maps.Equal(VisibleMetadata(kind, extra), ids) {
				t.Fatal("unapproved field")
			}
			for key := range ids {
				partial := maps.Clone(ids)
				partial[key] = " "
				if (Notification{Type: kind, Metadata: partial}).ValidateLink() == nil || len(VisibleMetadata(kind, partial)) != 0 {
					t.Fatal("blank ID")
				}
				delete(partial, key)
				if len(partial) > 0 && ((Notification{Type: kind, Metadata: partial}).ValidateLink() == nil || len(VisibleMetadata(kind, partial)) != 0) {
					t.Fatal("partial link")
				}
			}
		})
	}
}
