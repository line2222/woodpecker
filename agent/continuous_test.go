package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestIsContinuousGoal(t *testing.T) {
	cases := []struct {
		goal string
		want bool
	}{
		// Real task goals from the field: one finding is progress, not completion.
		{"持续挖掘并发现已知的安全漏洞（产出可核验的漏洞发现结果）", true},
		{"测试中国移动资产 持续挖掘高危漏洞", true},
		{"不断挖掘目标站点的高危漏洞", true},
		{"长期监测核心业务系统的安全漏洞", true},
		{"Continuously hunt for security vulnerabilities in the target", true},
		{"Keep mining vulnerabilities in this site", true},
		// One-shot deliverables must still auto-complete normally.
		{"获取目标后台管理员权限", false},
		{"发现并验证一个 SQL 注入漏洞", false},
		{"测试持续集成平台是否存在越权访问", false},
		{"对 https://dms.example.com/ 完成全量漏洞扫描并输出报告", false},
		{"", false},
	}
	for _, c := range cases {
		if got := IsContinuousGoal(c.goal); got != c.want {
			t.Errorf("IsContinuousGoal(%q) = %v, want %v", c.goal, got, c.want)
		}
	}
}

func TestContinuousGoalPromptAddsOverrideNotice(t *testing.T) {
	continuous := plannerSystemWithMode("持续挖掘并发现已知的安全漏洞", "/data", "/data", true)
	if !strings.Contains(continuous, "持续挖掘型任务") {
		t.Fatalf("continuous planner prompt missing hard-rule notice")
	}
	oneShot := plannerSystemWithMode("获取目标后台管理员权限", "/data", "/data", false)
	if strings.Contains(oneShot, "持续挖掘型任务") {
		t.Fatalf("one-shot planner prompt must not get the continuous notice")
	}
}

func TestContinuousGoalRejectsGoalCompletionTools(t *testing.T) {
	ts := NewToolSet(nil, "planner")
	ts.SetContinuousGoal(true)

	// prove_goal must refuse before touching the store, leaving the goal open.
	res, err := ts.proveGoal().Call(context.Background(), json.RawMessage(`{"goal_id":1,"evidence_id":2,"reason":"found one"}`), nil)
	if err != nil {
		t.Fatalf("prove_goal transport error: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Flatten(), "持续挖掘") {
		t.Fatalf("want continuous-goal refusal, got IsError=%v %q", res.IsError, res.Flatten())
	}
	if ts.GoalMet {
		t.Fatal("prove_goal must not set GoalMet for a continuous goal")
	}

	res, err = ts.goalMet().Call(context.Background(), json.RawMessage(`{"reason":"done"}`), nil)
	if err != nil {
		t.Fatalf("goal_met transport error: %v", err)
	}
	if !res.IsError || !strings.Contains(res.Flatten(), "持续挖掘") {
		t.Fatalf("want continuous-goal refusal, got IsError=%v %q", res.IsError, res.Flatten())
	}
	if ts.GoalMet {
		t.Fatal("goal_met must not set GoalMet for a continuous goal")
	}
}
