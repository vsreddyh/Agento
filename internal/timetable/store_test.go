package timetable

import (
	"context"
	"os"
	"testing"

	"agento/internal/mongo"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	uri := os.Getenv("MONGODB_URI")
	if uri == "" {
		t.Skip("MONGODB_URI not set")
	}
	const dbName = "timetable_test"
	ctx := context.Background()
	c, err := mongo.ConnectURI(uri)
	if err != nil {
		t.Skipf("mongo unreachable: %v", err)
	}
	if err := c.Database(dbName).Drop(ctx); err != nil {
		t.Fatalf("drop test db: %v", err)
	}
	s, err := New(uri, dbName)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = c.Database(dbName).Drop(ctx) })
	return s
}

func TestEntryCRUDAndClaim(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	in := Entry{
		Name: "Nails", Description: "Trim your nails", SpeakName: "trim your nails",
		DueTime: "10:00", EstimatedMinutes: 15, Parallelable: false,
		Every: 1, Unit: "weeks", StartDate: "2026-12-19", // Saturday
	}
	created, err := s.Create(ctx, in)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	id, _ := created["id"].(string)
	if id == "" || created["name"] != "Nails" || created["start_date"] != "2026-12-19" {
		t.Fatalf("created entry: %v", created)
	}
	if _, ok := created["_id"]; ok {
		t.Fatalf("wire shape leaked _id: %v", created)
	}

	got, err := s.Get(ctx, id)
	if err != nil || got["name"] != "Nails" {
		t.Fatalf("Get: %v %v", got, err)
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 1 || list[0]["id"] != id {
		t.Fatalf("List: %v %v", list, err)
	}

	// Full update affects the entry only, not any generated task.
	in.Name = "Morning stretch"
	in.DueTime = "07:00"
	updated, err := s.Update(ctx, id, in)
	if err != nil || updated["name"] != "Morning stretch" || updated["due_time"] != "07:00" {
		t.Fatalf("Update: %v %v", updated, err)
	}
	got, err = s.Get(ctx, id)
	if err != nil || got["name"] != "Morning stretch" {
		t.Fatalf("Get after update: %v %v", got, err)
	}

	// Once-only claim keyed by (entry, scheduled_for).
	ok, err := s.Claim(ctx, id, "2026-12-19", "6b33f7b8257d149d975ad70e")
	if err != nil || !ok {
		t.Fatalf("first claim: %v %v", ok, err)
	}
	ok, err = s.Claim(ctx, id, "2026-12-19", "6b33f7b8257d149d975ad70f")
	if err != nil || ok {
		t.Fatalf("duplicate claim accepted: %v %v", ok, err)
	}
	ok, err = s.Claim(ctx, id, "2026-12-26", "6b33f7b8257d149d975ad70e")
	if err != nil || !ok {
		t.Fatalf("next-day claim: %v %v", ok, err)
	}

	if err := s.Delete(ctx, id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.Get(ctx, id); err == nil {
		t.Fatal("Get after delete succeeded")
	}
	list, err = s.List(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("List after delete: %v %v", list, err)
	}
}

func TestEntryValidationAndNotFound(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()
	bad := []Entry{
		{Name: "", DueTime: "10:00", Every: 1, Unit: "days", StartDate: "2026-12-19"},
		{Name: "x", DueTime: "25:00", Every: 1, Unit: "days", StartDate: "2026-12-19"},
		{Name: "x", DueTime: "10:00", EstimatedMinutes: -1, Every: 1, Unit: "days", StartDate: "2026-12-19"},
		{Name: "x", DueTime: "10:00", Days: []string{"sat"}, StartDate: "2026-12-20"}, // Sunday mismatch
	}
	for i, e := range bad {
		if _, err := s.Create(ctx, e); err == nil {
			t.Errorf("bad entry %d accepted: %+v", i, e)
		}
	}
	if _, err := s.Get(ctx, "68fakeid0000000000000000"); err == nil {
		t.Fatal("unknown id Get succeeded")
	}
	if _, err := s.Update(ctx, "68fakeid0000000000000000", bad[1]); err == nil {
		t.Fatal("unknown id Update succeeded")
	}
	if err := s.Delete(ctx, "68fakeid0000000000000000"); err == nil {
		t.Fatal("unknown id Delete succeeded")
	}
}
