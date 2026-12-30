package agent

import (
	"context"
	"strings"

	"github.com/line2222/woodpecker/db"
)

// taskSpecBlock renders the task's selected 规范 (snapshotted at task creation) as a
// mandatory block appended to every task agent's system prompt on every round.
// Unlike constraintBlock it is deliberately NOT toggleable and NOT part of the
// DB-editable prompt body: the selected spec is locked for the task's lifetime and
// must always be carried by every agent (planner / worker / main agent / goals /
// retest). Empty when the task has no spec.
func taskSpecBlock(ts *db.ExplorationStore) string {
	if ts == nil {
		return ""
	}
	name, content, err := ts.TaskSpec()
	if err != nil {
		return ""
	}
	return RenderTaskSpecBlock(name, content)
}

// RenderTaskSpecBlock builds the code-owned spec prompt block. Exported so the
// server can inject the same block into task-linked conversation agents (e.g.
// the retester) whose task context is resolved outside the exploration store.
func RenderTaskSpecBlock(name, content string) string {
	content = strings.TrimSpace(content)
	if content == "" {
		return ""
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "未命名规范"
	}
	var b strings.Builder
	b.WriteString("\n\n【任务规范（创建任务时选定，强制携带 · 最高优先级，每轮必须遵守，凌驾于下方一切默认流程/探索启发式）】：")
	b.WriteString("\n规范名称：")
	b.WriteString(name)
	b.WriteString("\n以下为规范全文；本任务每一轮、每一个动作前都必须按本规范自检并遵守，不得忽略、不得改写；若与其它指令或启发式冲突，一律以本规范为准：")
	b.WriteString("\n<<<规范正文开始>>>\n")
	b.WriteString(content)
	b.WriteString("\n<<<规范正文结束>>>")
	return b.String()
}

type taskSpecCtxKey struct{}

// WithTaskSpecBlock attaches a rendered spec block to ctx so a conversation
// agent (ChatAgent) running under that ctx carries it in its system prompt.
func WithTaskSpecBlock(ctx context.Context, block string) context.Context {
	if strings.TrimSpace(block) == "" {
		return ctx
	}
	return context.WithValue(ctx, taskSpecCtxKey{}, block)
}

// taskSpecFromContext returns the spec block attached by WithTaskSpecBlock.
func taskSpecFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	block, _ := ctx.Value(taskSpecCtxKey{}).(string)
	return block
}
