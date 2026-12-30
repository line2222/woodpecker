package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/line2222/woodpecker/db"
)

func TestRenderTaskSpecBlock(t *testing.T) {
	if got := RenderTaskSpecBlock("规范A", "  \n "); got != "" {
		t.Fatalf("blank content should render empty, got %q", got)
	}
	block := RenderTaskSpecBlock("SRC 挖洞规范", "第一条：先判范围\n第二条：不挖 CORS")
	if !strings.Contains(block, "任务规范") || !strings.Contains(block, "强制携带") {
		t.Fatalf("spec block missing mandatory framing: %q", block)
	}
	if !strings.Contains(block, "SRC 挖洞规范") || !strings.Contains(block, "第一条：先判范围") {
		t.Fatalf("spec block missing name/content: %q", block)
	}
	if !strings.Contains(block, "最高优先级") {
		t.Fatalf("spec block missing priority framing: %q", block)
	}
	// Unnamed specs still render a readable header.
	if unnamed := RenderTaskSpecBlock("", "规则正文"); !strings.Contains(unnamed, "未命名规范") {
		t.Fatalf("unnamed spec should use fallback name: %q", unnamed)
	}
}

func TestTaskSpecBlockFromStore(t *testing.T) {
	d := testDB(t)
	defer d.Close()

	specName := fmt.Sprintf("agent-spec-test-%d", time.Now().UnixNano())
	spec, err := d.CreateTaskSpec(db.TaskSpecInput{
		Name:    specName,
		Content: "规范正文：只做未授权只读，不破坏线上。",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = d.DeleteTaskSpec(spec.ID) })
	task, err := d.CreateTaskWithOptions("spec task", "goal", db.TaskCreateOptions{SpecID: &spec.ID})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(task.ID) })

	ts := d.Exploration(task.ExplorationID)
	block := taskSpecBlock(ts)
	if !strings.Contains(block, specName) || !strings.Contains(block, "只做未授权只读") {
		t.Fatalf("taskSpecBlock missing snapshot: %q", block)
	}

	// A task without a spec renders nothing (agents stay unchanged).
	plain, err := d.CreateTaskWithOptions("plain task", "goal", db.TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.DeleteTask(plain.ID) })
	if got := taskSpecBlock(d.Exploration(plain.ExplorationID)); got != "" {
		t.Fatalf("task without spec should render empty, got %q", got)
	}
	if got := taskSpecBlock(nil); got != "" {
		t.Fatalf("nil store should render empty, got %q", got)
	}
}

func TestTaskSpecContextBlock(t *testing.T) {
	ctx := context.Background()
	if got := taskSpecFromContext(ctx); got != "" {
		t.Fatalf("empty ctx should carry no spec, got %q", got)
	}
	block := RenderTaskSpecBlock("规范B", "正文B")
	ctx = WithTaskSpecBlock(ctx, block)
	if got := taskSpecFromContext(ctx); got != block {
		t.Fatalf("ctx spec = %q, want %q", got, block)
	}
	if got := taskSpecFromContext(WithTaskSpecBlock(context.Background(), "  ")); got != "" {
		t.Fatalf("blank block should not be attached, got %q", got)
	}
}
