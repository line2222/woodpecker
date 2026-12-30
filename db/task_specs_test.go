package db

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestTaskSpecCRUDAndTaskSnapshotLock(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	suffix := time.Now().UnixNano()
	name := fmt.Sprintf("spec-%d", suffix)
	created, err := d.CreateTaskSpec(TaskSpecInput{
		Name:        "  " + strings.ToUpper(name) + "  ",
		Description: "  initial description  ",
		Content:     "  第一条规则\n第二条规则  ",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.DeleteTaskSpec(created.ID) })
	if created.Name != strings.ToUpper(name) || created.Description != "initial description" {
		t.Fatalf("spec was not normalized: %+v", created)
	}
	if created.Content != "第一条规则\n第二条规则" {
		t.Fatalf("spec content was not trimmed: %q", created.Content)
	}

	if _, err := d.CreateTaskSpec(TaskSpecInput{Name: name, Content: "dup"}); !errors.Is(err, ErrTaskSpecNameConflict) {
		t.Fatalf("case-insensitive duplicate error = %v, want %v", err, ErrTaskSpecNameConflict)
	}

	got, err := d.GetTaskSpec(created.ID)
	if err != nil || got == nil || got.Name != created.Name || got.Content != created.Content {
		t.Fatalf("GetTaskSpec = %+v, %v", got, err)
	}
	listed, err := d.ListTaskSpecs()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, spec := range listed {
		if spec.ID == created.ID {
			found = true
			if spec.Content != "" {
				t.Fatalf("list view should omit content, got %q", spec.Content)
			}
		}
	}
	if !found {
		t.Fatalf("created spec %d missing from list", created.ID)
	}

	// Task creation snapshots the spec content; later spec edits/deletes must not
	// change what an existing task carries.
	specID := created.ID
	task, err := d.CreateTaskWithOptions("spec task", "goal", TaskCreateOptions{SpecID: &specID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })
	if task.SpecID == nil || *task.SpecID != created.ID || task.SpecName != created.Name {
		t.Fatalf("task spec fields = %+v", task)
	}
	ts := d.Exploration(task.ExplorationID)
	specName, specContent, err := ts.TaskSpec()
	if err != nil || specName != created.Name || specContent != created.Content {
		t.Fatalf("TaskSpec = %q, %q, %v", specName, specContent, err)
	}

	newContent := "更新后的规范正文"
	patched, err := d.PatchTaskSpec(created.ID, TaskSpecPatch{Content: &newContent})
	if err != nil || patched.Content != newContent {
		t.Fatalf("PatchTaskSpec = %+v, %v", patched, err)
	}
	if _, content, _ := ts.TaskSpec(); content != created.Content {
		t.Fatalf("task snapshot changed after spec edit: %q", content)
	}
	if deleted, err := d.DeleteTaskSpec(created.ID); err != nil || !deleted {
		t.Fatalf("DeleteTaskSpec = %v, %v", deleted, err)
	}
	if _, content, _ := ts.TaskSpec(); content != created.Content {
		t.Fatalf("task snapshot changed after spec delete: %q", content)
	}
	reloaded, err := d.GetTask(task.ID)
	if err != nil || reloaded == nil || reloaded.SpecName != created.Name {
		t.Fatalf("reloaded task lost spec snapshot: %+v, %v", reloaded, err)
	}
	// spec_id is provenance only; the FK nulls it once the library entry is gone,
	// while the task keeps carrying the snapshot.
	if reloaded.SpecID != nil {
		t.Fatalf("spec_id should be cleared after spec delete, got %v", *reloaded.SpecID)
	}

	// Invalid / missing spec ids are rejected at creation.
	bad := int64(0)
	if _, err := d.CreateTaskWithOptions("bad spec", "goal", TaskCreateOptions{SpecID: &bad}); !errors.Is(err, ErrTaskSpecInvalid) {
		t.Fatalf("zero spec id error = %v, want %v", err, ErrTaskSpecInvalid)
	}
	missing := int64(1 << 60)
	if _, err := d.CreateTaskWithOptions("missing spec", "goal", TaskCreateOptions{SpecID: &missing}); !errors.Is(err, ErrTaskSpecNotFound) {
		t.Fatalf("missing spec id error = %v, want %v", err, ErrTaskSpecNotFound)
	}

	// Validation limits.
	if _, err := d.CreateTaskSpec(TaskSpecInput{Name: "", Content: "x"}); !errors.Is(err, ErrTaskSpecInvalid) {
		t.Fatalf("empty name error = %v, want %v", err, ErrTaskSpecInvalid)
	}
	if _, err := d.CreateTaskSpec(TaskSpecInput{Name: "no content", Content: "  "}); !errors.Is(err, ErrTaskSpecInvalid) {
		t.Fatalf("empty content error = %v, want %v", err, ErrTaskSpecInvalid)
	}
	if _, err := d.CreateTaskSpec(TaskSpecInput{Name: "too long", Content: strings.Repeat("规", MaxTaskSpecContentRunes+1)}); !errors.Is(err, ErrTaskSpecInvalid) {
		t.Fatalf("overlong content error = %v, want %v", err, ErrTaskSpecInvalid)
	}
	if _, err := d.CreateTaskSpec(TaskSpecInput{Name: strings.Repeat("名", MaxTaskSpecNameRunes+1), Content: "x"}); !errors.Is(err, ErrTaskSpecInvalid) {
		t.Fatalf("overlong name error = %v, want %v", err, ErrTaskSpecInvalid)
	}
}

func TestTaskSpecDisjointPatchesCompose(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()

	created, err := d.CreateTaskSpec(TaskSpecInput{
		Name:        fmt.Sprintf("concurrent-spec-%d", time.Now().UnixNano()),
		Description: "initial description",
		Content:     "initial content",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.DeleteTaskSpec(created.ID) })

	description := "patched description"
	content := "patched content"
	start := make(chan struct{})
	errs := make(chan error, 2)
	for _, patch := range []TaskSpecPatch{{Description: &description}, {Content: &content}} {
		patch := patch
		go func() {
			<-start
			_, err := d.PatchTaskSpec(created.ID, patch)
			errs <- err
		}()
	}
	close(start)
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	got, err := d.GetTaskSpec(created.ID)
	if err != nil || got == nil {
		t.Fatalf("GetTaskSpec = %+v, %v", got, err)
	}
	if got.Description != description || got.Content != content || got.Name != created.Name {
		t.Fatalf("disjoint patches were lost: %+v", got)
	}
}
