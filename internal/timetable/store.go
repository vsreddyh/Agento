package timetable

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"agento/internal/mongostore"
	"agento/internal/tasks"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	mongoDrv "go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	entriesColl          = "timetable_entries"
	materializationsColl = "timetable_materializations"
)

var timeRE = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// StoreError is the domain error shape; NotFound maps to 404 in the HTTP
// layer by flag rather than by matching error text.
type StoreError struct {
	Msg      string
	NotFound bool
}

func (e *StoreError) Error() string { return e.Msg }

func fail(format string, args ...any) error {
	return &StoreError{Msg: fmt.Sprintf(format, args...)}
}

// Entry is the full editable Timetable entry. Tasks materialize from it at
// IST midnight with their own due_date/due_time snapshots (#709).
type Entry struct {
	Name             string
	Description      string
	SpeakName        string
	DueTime          string
	EstimatedMinutes int
	Parallelable     bool
	Every            int
	Unit             string
	Days             []string
	StartDate        string
}

// Store is the MongoDB backend for Timetable entries and the once-only
// materialization ledger.
type Store struct {
	client          *mongoDrv.Client
	db              *mongoDrv.Database
	entries         *mongoDrv.Collection
	materializations *mongoDrv.Collection
}

func New(uri, dbName string) (*Store, error) {
	c, db, err := mongostore.Open(uri, dbName)
	if err != nil {
		return nil, err
	}
	s := &Store{
		client:          c,
		db:              db,
		entries:         db.Collection(entriesColl),
		materializations: db.Collection(materializationsColl),
	}
	if err := s.EnsureSchema(context.Background()); err != nil {
		return nil, err
	}
	return s, nil
}

func FromEnv() (*Store, error) {
	uri, db := mongostore.Env()
	return New(uri, db)
}

// EnsureSchema creates the unique ledger key that makes every
// (timetable_entry_id, scheduled_for) pair once-only. It is independent of
// the generated task, so a retry cannot resurrect a completed/skipped/deleted
// task.
func (s *Store) EnsureSchema(ctx context.Context) error {
	if _, err := s.entries.Indexes().CreateMany(ctx, []mongoDrv.IndexModel{
		{Keys: bson.D{{Key: "start_date", Value: 1}}, Options: options.Index().SetName("start_date_1")},
	}); err != nil {
		return err
	}
	_, err := s.materializations.Indexes().CreateOne(ctx, mongoDrv.IndexModel{
		Keys: bson.D{{Key: "timetable_entry_id", Value: 1}, {Key: "scheduled_for", Value: 1}},
		Options: options.Index().SetName("entry_scheduled_uniq").SetUnique(true),
	})
	return err
}

// validate normalizes and checks one entry before any write.
func validate(e *Entry) (tasks.Repeat, error) {
	e.Name = strings.TrimSpace(e.Name)
	e.Description = strings.TrimSpace(e.Description)
	e.SpeakName = strings.TrimSpace(e.SpeakName)
	e.DueTime = strings.TrimSpace(e.DueTime)
	e.StartDate = strings.TrimSpace(e.StartDate)
	if e.Name == "" {
		return tasks.Repeat{}, fail("name is required")
	}
	if len(e.Name) > 200 {
		return tasks.Repeat{}, fail("name must be at most 200 bytes")
	}
	if len(e.Description) > 2000 {
		return tasks.Repeat{}, fail("description must be at most 2000 bytes")
	}
	if len(e.SpeakName) > 200 {
		return tasks.Repeat{}, fail("speak_name must be at most 200 bytes")
	}
	if !timeRE.MatchString(e.DueTime) {
		return tasks.Repeat{}, fail("due_time must be HH:MM")
	}
	if e.EstimatedMinutes < 0 {
		return tasks.Repeat{}, fail("estimated_minutes must be >= 0")
	}
	rep := tasks.Repeat{Every: e.Every, Unit: e.Unit, Days: e.Days}.Normalize()
	rule := Rule{Every: rep.Every, Unit: rep.Unit, Days: rep.Days}
	if err := rule.Validate(e.StartDate); err != nil {
		return tasks.Repeat{}, fail("%s", err)
	}
	e.Every, e.Unit, e.Days = rep.Every, rep.Unit, rep.Days
	return rep, nil
}

func doc(e Entry, id primitive.ObjectID, now time.Time) bson.M {
	days := e.Days
	if days == nil {
		days = []string{}
	}
	return bson.M{
		"_id":               id,
		"name":              e.Name,
		"description":       e.Description,
		"speak_name":        e.SpeakName,
		"due_time":          e.DueTime,
		"estimated_minutes": e.EstimatedMinutes,
		"parallelable":      e.Parallelable,
		"repeat_every":      e.Every,
		"repeat_unit":       e.Unit,
		"repeat_days":       days,
		"start_date":        e.StartDate,
		"createdAt":         now,
		"updatedAt":         now,
	}
}

func stringSlice(raw []any) []string {
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// canonical converts a stored document to the wire shape (id, not _id;
// RFC3339 timestamps; repeat_days as []string) for both in-memory docs from
// Create/Update and MongoDB-decoded docs from List/Get.
func canonical(d bson.M) bson.M {
	out := bson.M{}
	for k, v := range d {
		switch k {
		case "_id":
			if oid, ok := v.(primitive.ObjectID); ok {
				out["id"] = oid.Hex()
			}
			continue
		case "createdAt", "updatedAt":
			switch t := v.(type) {
			case time.Time:
				out[k] = t.UTC().Format(time.RFC3339)
				continue
			case primitive.DateTime:
				out[k] = t.Time().UTC().Format(time.RFC3339)
				continue
			}
		case "repeat_days":
			switch raw := v.(type) {
			case []string:
				out[k] = raw
				continue
			case []any:
				out[k] = stringSlice(raw)
				continue
			case primitive.A:
				out[k] = stringSlice([]any(raw))
				continue
			}
		}
		out[k] = v
	}
	if out["repeat_days"] == nil {
		out["repeat_days"] = []string{}
	}
	return out
}

// List returns every entry. The handler computes next_materialization per
// entry and sorts/pages globally, so the store must not cap the set before
// the sort (capping here would hide the newest entries and falsify total).
func (s *Store) List(ctx context.Context) ([]bson.M, error) {
	cur, err := s.entries.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "start_date", Value: 1}}))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	rows := []bson.M{}
	for cur.Next(ctx) {
		var d bson.M
		if err := cur.Decode(&d); err != nil {
			return nil, err
		}
		rows = append(rows, canonical(d))
	}
	return rows, cur.Err()
}

func (s *Store) Get(ctx context.Context, id string) (bson.M, error) {
	oid, err := primitive.ObjectIDFromHex(strings.TrimSpace(id))
	if err != nil {
		return nil, fail("'%s' is not a timetable entry id", id)
	}
	var d bson.M
	if err := s.entries.FindOne(ctx, bson.M{"_id": oid}).Decode(&d); err != nil {
		if errors.Is(err, mongoDrv.ErrNoDocuments) {
			return nil, &StoreError{Msg: "unknown timetable entry id '" + oid.Hex() + "'", NotFound: true}
		}
		return nil, err
	}
	return canonical(d), nil
}

func (s *Store) Create(ctx context.Context, e Entry) (bson.M, error) {
	if _, err := validate(&e); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	id := primitive.NewObjectID()
	d := doc(e, id, now)
	if _, err := s.entries.InsertOne(ctx, d); err != nil {
		return nil, err
	}
	return canonical(d), nil
}

func (s *Store) Update(ctx context.Context, id string, e Entry) (bson.M, error) {
	oid, err := primitive.ObjectIDFromHex(strings.TrimSpace(id))
	if err != nil {
		return nil, fail("'%s' is not a timetable entry id", id)
	}
	if _, err := validate(&e); err != nil {
		return nil, err
	}
	var existing bson.M
	if err := s.entries.FindOne(ctx, bson.M{"_id": oid}).Decode(&existing); err != nil {
		if errors.Is(err, mongoDrv.ErrNoDocuments) {
			return nil, &StoreError{Msg: "unknown timetable entry id '" + oid.Hex() + "'", NotFound: true}
		}
		return nil, err
	}
	createdAt, _ := existing["createdAt"].(time.Time)
	d := doc(e, oid, createdAt)
	if v, ok := existing["createdAt"]; ok {
		d["createdAt"] = v
	}
	d["updatedAt"] = time.Now().UTC()
	res, err := s.entries.ReplaceOne(ctx, bson.M{"_id": oid}, d)
	if err != nil {
		return nil, err
	}
	if res.MatchedCount == 0 {
		return nil, &StoreError{Msg: "unknown timetable entry id '" + oid.Hex() + "'", NotFound: true}
	}
	return canonical(d), nil
}

// Delete removes the Timetable entry only. Already-materialized tasks are
// untouched and no future tasks are created for this entry (#709).
func (s *Store) Delete(ctx context.Context, id string) error {
	oid, err := primitive.ObjectIDFromHex(strings.TrimSpace(id))
	if err != nil {
		return fail("'%s' is not a timetable entry id", id)
	}
	res, err := s.entries.DeleteOne(ctx, bson.M{"_id": oid})
	if err != nil {
		return err
	}
	if res.DeletedCount == 0 {
		return &StoreError{Msg: "unknown timetable entry id '" + oid.Hex() + "'", NotFound: true}
	}
	return nil
}

// Claim records one materialization of entryID for scheduledFor, keyed by the
// unique (timetable_entry_id, scheduled_for) index. It returns false when that
// pair was already claimed — regardless of whether the generated task still
// exists — so retries never resurrect a completed, skipped or deleted task.
func (s *Store) Claim(ctx context.Context, entryID, scheduledFor, taskID string) (bool, error) {
	eid, err := primitive.ObjectIDFromHex(entryID)
	if err != nil {
		return false, fail("'%s' is not a timetable entry id", entryID)
	}
	tid, err := primitive.ObjectIDFromHex(taskID)
	if err != nil {
		return false, fail("'%s' is not a task id", taskID)
	}
	_, err = s.materializations.InsertOne(ctx, bson.M{
		"timetable_entry_id": eid,
		"scheduled_for":      scheduledFor,
		"task_id":            tid,
		"createdAt":          time.Now().UTC(),
	})
	if mongoDrv.IsDuplicateKeyError(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
