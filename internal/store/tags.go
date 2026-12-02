package store

import (
	"context"
	"strings"
)

// Tags is the fixed vocabulary of measurement tags: the context that explains
// a jump of weight or impedance to a person or an AI agent. A closed list (not
// free text) keeps them filterable and translatable.
var Tags = []string{
	"after_workout", // after training
	"after_meal",    // just ate or drank
	"evening",       // weighed in the evening, not in the morning
	"clothed",       // in clothes or shoes
	"with_object",   // carrying something (a child, a pet, a bag)
	"illness",       // ill
	"holiday",       // on holiday or travelling
}

// NormalizeTags checks tags against the vocabulary and returns them without
// duplicates, in the order of Tags. Names are case-insensitive; "-" and " "
// count as "_".
func NormalizeTags(in []string) ([]string, error) {
	have := map[string]bool{}
	for _, t := range in {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" {
			continue
		}
		t = strings.NewReplacer("-", "_", " ", "_").Replace(t)
		known := false
		for _, k := range Tags {
			if k == t {
				known = true
			}
		}
		if !known {
			return nil, invalid("unknown tag %q (known: %s)", t, strings.Join(Tags, ", "))
		}
		have[t] = true
	}
	out := []string{}
	for _, k := range Tags {
		if have[k] {
			out = append(out, k)
		}
	}
	return out, nil
}

func joinTags(tags []string) string { return strings.Join(tags, ",") }

func splitTags(s string) []string {
	if s == "" {
		return []string{}
	}
	return strings.Split(s, ",")
}

// SetMeasurementContext replaces the tags and the note of a measurement; they
// are the only parts of a stored measurement that may be edited. It bumps the
// data revision of the person it belongs to (the update trigger).
func (s *Store) SetMeasurementContext(ctx context.Context, id int64, tags []string, note string) error {
	norm, err := NormalizeTags(tags)
	if err != nil {
		return err
	}
	res, err := s.q.ExecContext(ctx, `UPDATE measurements SET tags = ?, note = ? WHERE id = ?`, joinTags(norm), nullString(strings.TrimSpace(note)), id)
	if err != nil {
		return mapErr(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
