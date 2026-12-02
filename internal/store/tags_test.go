package store

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestNormalizeTags(t *testing.T) {
	got, err := NormalizeTags([]string{"Evening", " after-workout ", "evening", "", "with object"})
	if err != nil || !reflect.DeepEqual(got, []string{"after_workout", "evening", "with_object"}) {
		t.Errorf("got %v %v", got, err)
	}
	if got, err := NormalizeTags(nil); err != nil || got == nil || len(got) != 0 {
		t.Errorf("nil input: %#v %v", got, err)
	}
	if _, err := NormalizeTags([]string{"evening", "drunk"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown tag: %v", err)
	}
}

func TestTagsRoundTripAndEditing(t *testing.T) {
	s := openTemp(t)
	jan := newPerson(t, s, "jan")
	at := time.Date(2026, 5, 1, 6, 0, 0, 0, time.UTC)

	m := weight(80, at)
	m.PersonID, m.Status = &jan.ID, StatusManual
	m.Tags = []string{"illness", "evening"}
	saved, err := s.InsertMeasurement(ctx, m)
	if err != nil || !reflect.DeepEqual(saved.Tags, []string{"evening", "illness"}) {
		t.Fatalf("insert: %+v %v", saved.Tags, err)
	}
	plain, _ := s.InsertMeasurement(ctx, weight(70, at.Add(time.Hour)))
	if plain.Tags == nil || len(plain.Tags) != 0 {
		t.Errorf("no tags must be an empty list: %#v", plain.Tags)
	}
	if _, err := s.InsertMeasurement(ctx, func() Measurement { x := weight(71, at); x.Tags = []string{"nope"}; return x }()); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown tag on insert: %v", err)
	}

	before := rev(t, s, jan.ID)
	if err := s.SetMeasurementContext(ctx, saved.ID, []string{"after_workout"}, "  hard run "); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetMeasurement(ctx, saved.ID)
	if !reflect.DeepEqual(got.Tags, []string{"after_workout"}) || got.Note != "hard run" {
		t.Errorf("after edit: %+v", got)
	}
	if rev(t, s, jan.ID) == before {
		t.Error("editing the context must bump the data revision of the person (the export changes)")
	}
	if err := s.SetMeasurementContext(ctx, saved.ID, nil, ""); err != nil {
		t.Fatal(err)
	}
	if got, _ = s.GetMeasurement(ctx, saved.ID); len(got.Tags) != 0 || got.Note != "" {
		t.Errorf("cleared: %+v", got)
	}
	if err := s.SetMeasurementContext(ctx, saved.ID, []string{"x"}, ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown tag on edit: %v", err)
	}
	if err := s.SetMeasurementContext(ctx, 9999, nil, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing measurement: %v", err)
	}
}
