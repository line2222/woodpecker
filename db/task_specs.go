package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

const (
	MaxTaskSpecNameRunes        = 120
	MaxTaskSpecDescriptionRunes = 2000
	MaxTaskSpecContentRunes     = 100000
)

var (
	ErrTaskSpecInvalid      = errors.New("invalid task spec")
	ErrTaskSpecNameConflict = errors.New("task spec name already exists")
	ErrTaskSpecNotFound     = errors.New("task spec not found")
)

// TaskSpec is one reusable 规范 (standard/specification) document. A task may
// select one at creation; its full content is then snapshotted onto the task
// row and carried by every task agent on every round.
type TaskSpec struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	NKey        string    `json:"-"`
	Description string    `json:"description"`
	Content     string    `json:"content,omitempty"` // omitted in list views
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// TaskSpecInput is the create/update payload after normalization.
type TaskSpecInput struct {
	Name        string
	Description string
	Content     string
}

// TaskSpecPatch changes only fields flagged as set (nil = leave unchanged).
type TaskSpecPatch struct {
	Name        *string
	Description *string
	Content     *string
}

const taskSpecCols = `id, name, nkey, description, content, created_at, updated_at`

func scanTaskSpec(row interface{ Scan(...any) error }) (TaskSpec, error) {
	var t TaskSpec
	err := row.Scan(&t.ID, &t.Name, &t.NKey, &t.Description, &t.Content, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}

func taskSpecName(name string) string { return strings.Join(strings.Fields(name), " ") }

func taskSpecNKey(name string) string { return strings.ToLower(taskSpecName(name)) }

func normalizeTaskSpecInput(in TaskSpecInput) (TaskSpecInput, string, error) {
	in.Name = taskSpecName(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	in.Content = strings.TrimSpace(in.Content)
	switch {
	case in.Name == "":
		return in, "", fmt.Errorf("%w: name is required", ErrTaskSpecInvalid)
	case utf8.RuneCountInString(in.Name) > MaxTaskSpecNameRunes:
		return in, "", fmt.Errorf("%w: name exceeds %d characters", ErrTaskSpecInvalid, MaxTaskSpecNameRunes)
	case utf8.RuneCountInString(in.Description) > MaxTaskSpecDescriptionRunes:
		return in, "", fmt.Errorf("%w: description exceeds %d characters", ErrTaskSpecInvalid, MaxTaskSpecDescriptionRunes)
	case in.Content == "":
		return in, "", fmt.Errorf("%w: content is required", ErrTaskSpecInvalid)
	case utf8.RuneCountInString(in.Content) > MaxTaskSpecContentRunes:
		return in, "", fmt.Errorf("%w: content exceeds %d characters", ErrTaskSpecInvalid, MaxTaskSpecContentRunes)
	}
	return in, taskSpecNKey(in.Name), nil
}

func normalizeTaskSpecPatch(patch TaskSpecPatch) (TaskSpecPatch, *string, error) {
	if patch.Name == nil && patch.Description == nil && patch.Content == nil {
		return patch, nil, fmt.Errorf("%w: no fields supplied", ErrTaskSpecInvalid)
	}
	var nkey *string
	if patch.Name != nil {
		name := taskSpecName(*patch.Name)
		if name == "" {
			return patch, nil, fmt.Errorf("%w: name is required", ErrTaskSpecInvalid)
		}
		if utf8.RuneCountInString(name) > MaxTaskSpecNameRunes {
			return patch, nil, fmt.Errorf("%w: name exceeds %d characters", ErrTaskSpecInvalid, MaxTaskSpecNameRunes)
		}
		key := taskSpecNKey(name)
		patch.Name = &name
		nkey = &key
	}
	if patch.Description != nil {
		description := strings.TrimSpace(*patch.Description)
		if utf8.RuneCountInString(description) > MaxTaskSpecDescriptionRunes {
			return patch, nil, fmt.Errorf("%w: description exceeds %d characters", ErrTaskSpecInvalid, MaxTaskSpecDescriptionRunes)
		}
		patch.Description = &description
	}
	if patch.Content != nil {
		content := strings.TrimSpace(*patch.Content)
		if content == "" {
			return patch, nil, fmt.Errorf("%w: content is required", ErrTaskSpecInvalid)
		}
		if utf8.RuneCountInString(content) > MaxTaskSpecContentRunes {
			return patch, nil, fmt.Errorf("%w: content exceeds %d characters", ErrTaskSpecInvalid, MaxTaskSpecContentRunes)
		}
		patch.Content = &content
	}
	return patch, nkey, nil
}

func taskSpecUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// CreateTaskSpec inserts one globally reusable 规范.
func (d *DB) CreateTaskSpec(in TaskSpecInput) (*TaskSpec, error) {
	in, nkey, err := normalizeTaskSpecInput(in)
	if err != nil {
		return nil, err
	}
	t, err := scanTaskSpec(d.QueryRow(`
INSERT INTO task_specs(name, nkey, description, content)
VALUES ($1,$2,$3,$4)
ON CONFLICT (nkey) DO NOTHING
RETURNING `+taskSpecCols, in.Name, nkey, in.Description, in.Content))
	if err == sql.ErrNoRows {
		return nil, ErrTaskSpecNameConflict
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// ListTaskSpecs returns specs without their (potentially large) content.
func (d *DB) ListTaskSpecs() ([]*TaskSpec, error) {
	rows, err := d.Query(`
SELECT id, name, nkey, description, ''::text AS content, created_at, updated_at
FROM task_specs
ORDER BY updated_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*TaskSpec{}
	for rows.Next() {
		t, err := scanTaskSpec(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, &t)
	}
	return out, rows.Err()
}

// GetTaskSpec returns nil when id does not exist.
func (d *DB) GetTaskSpec(id int64) (*TaskSpec, error) {
	t, err := scanTaskSpec(d.QueryRow(`SELECT `+taskSpecCols+` FROM task_specs WHERE id=$1`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// PatchTaskSpec atomically changes only the supplied fields.
func (d *DB) PatchTaskSpec(id int64, patch TaskSpecPatch) (*TaskSpec, error) {
	patch, nkey, err := normalizeTaskSpecPatch(patch)
	if err != nil {
		return nil, err
	}
	t, err := scanTaskSpec(d.QueryRow(`UPDATE task_specs
SET name=CASE WHEN $2 THEN $3::text ELSE name END,
    nkey=CASE WHEN $2 THEN $4::text ELSE nkey END,
    description=CASE WHEN $5 THEN $6::text ELSE description END,
    content=CASE WHEN $7 THEN $8::text ELSE content END
WHERE id=$1
RETURNING `+taskSpecCols,
		id,
		patch.Name != nil, patch.Name, nkey,
		patch.Description != nil, patch.Description,
		patch.Content != nil, patch.Content,
	))
	if err == sql.ErrNoRows {
		return nil, ErrTaskSpecNotFound
	}
	if taskSpecUniqueViolation(err) {
		return nil, ErrTaskSpecNameConflict
	}
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// DeleteTaskSpec deletes one spec and reports whether it existed. Tasks that
// already selected it keep their creation-time snapshot.
func (d *DB) DeleteTaskSpec(id int64) (bool, error) {
	result, err := d.Exec(`DELETE FROM task_specs WHERE id=$1`, id)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}
