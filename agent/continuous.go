package agent

import (
	"encoding/json"
	"regexp"

	"github.com/line2222/woodpecker/db"
)

// continuousGoalRe matches goals whose completion is inherently open-ended:
// "持续/不断/长期/一直 + 挖掘/发现/测试/扫描/渗透..." (and common English
// equivalents). Those goals are NOT boolean: a single verifiable finding is
// progress, not completion. The planner must keep producing new directions
// until the user pauses/stops the task or the task hits its time budget.
//
// The continuity marker must sit next to an action verb so unrelated phrases
// such as "测试持续集成平台" (a product name containing 持续) don't match.
var continuousGoalRe = regexp.MustCompile(`(?i)(?:` +
	`(?:持续|不断地?|长期地?|一直|源源不断|持续性地?)\s*(?:挖|挖掘|发现|测试|扫描|渗透|监测|监控|巡检|排查|探索|审计|寻找|找|狩猎|输出|产出|深入|跟踪)` +
	`|(?:深入|全面|尽可能(?:多|全面|深入))地?\s*(?:挖|挖掘|发现|测试|扫描|渗透|排查)` +
	`|(?:continuous(?:ly)?|ongoing(?:ly)?|keep\s+(?:hunting|mining|testing|scanning|finding)|continuously\s+(?:hunt|mine|test|scan|find|discover|pentest))` +
	`)`)

// IsContinuousGoal reports whether the goal text declares an open-ended /
// continuous mining objective rather than a one-shot deliverable. For such
// goals the goal-met auto-completion path is disabled: a finding proves
// progress, never "all done".
func IsContinuousGoal(goal string) bool {
	if goal == "" {
		return false
	}
	return continuousGoalRe.MatchString(goal)
}

// TaskIsContinuousGoal reports whether the task as a whole is an open-ended
// continuous-mining task. It accepts the task's original goal text and, when
// available, also inspects persisted goal nodes (the decomposer may drop the
// "持续" wording from a sub-goal while the task intent stays continuous).
func TaskIsContinuousGoal(taskGoal string, ts *db.ExplorationStore) bool {
	if IsContinuousGoal(taskGoal) {
		return true
	}
	if ts == nil {
		return false
	}
	goals, err := ts.ListByKind(db.KindGoal, 1000)
	if err != nil {
		return false
	}
	for _, n := range goals {
		var p struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(n.Payload, &p)
		if IsContinuousGoal(p.Text) {
			return true
		}
	}
	return false
}
