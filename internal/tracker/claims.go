package tracker

import (
	"fmt"
	"strings"

	"github.com/Visal-Sok/task-tracker/internal/store"
	"github.com/Visal-Sok/task-tracker/internal/task"
)

// checkClaim refuses a write to an item claimed by someone else.
func checkClaim(t task.Task, c Caller) error {
	if t.ClaimedBy != "" && t.ClaimedBy != c.ClaimID && !c.Force {
		return fmt.Errorf("claimed by %s since %s", t.ClaimedBy, t.ClaimedAt)
	}
	return nil
}

// clientPrefix is the client name lowercased, [a-z0-9] only, max 12.
func clientPrefix(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			if b.Len() == 12 {
				break
			}
		}
	}
	if b.Len() == 0 {
		return "agent"
	}
	return b.String()
}

// Claim takes a free task or subtask (or any one, with Force) and returns
// the new claim id.
func (tr *Tracker) Claim(id string, c Caller) (string, []string, error) {
	var claimID string
	var warnings []string
	err := tr.Store.Locked(func() error {
		t, err := tr.Store.Get(id)
		if err != nil {
			return err
		}
		if t.Type == "epic" {
			return fmt.Errorf("epics are not claimed; claim one of its tasks")
		}
		if store.IsArchived(t) {
			return fmt.Errorf("%s is archived", id)
		}
		if t.ClaimedBy != "" && !c.Force {
			return fmt.Errorf("claimed by %s since %s", t.ClaimedBy, t.ClaimedAt)
		}
		hex, err := tr.randHex(3)
		if err != nil {
			return err
		}
		claimID = clientPrefix(c.Name) + "-" + hex
		old := t.ClaimedBy
		t.ClaimedBy = claimID
		t.ClaimedAt = tr.now().Format("2006-01-02T15:04:05Z07:00")
		t.Status = "doing"
		if t.Started == "" {
			t.Started = tr.today()
		}
		if old != "" {
			t.AppendLog(tr.today(), "claim taken over from "+old, claimID)
		} else {
			t.AppendLog(tr.today(), "claimed", claimID)
		}
		warnings = tr.pushIfFlagged(&t)
		if err := tr.Store.Write(&t); err != nil {
			return err
		}
		warnings = append(warnings, tr.commit(id+": claim")...)
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	return claimID, warnings, nil
}

// Release frees a claim and puts the item back to todo.
func (tr *Tracker) Release(id string, c Caller) ([]string, error) {
	var warnings []string
	err := tr.Store.Locked(func() error {
		t, err := tr.Store.Get(id)
		if err != nil {
			return err
		}
		if t.ClaimedBy == "" {
			return fmt.Errorf("%s is not claimed", id)
		}
		if err := checkClaim(t, c); err != nil {
			return err
		}
		text := "released"
		if c.ClaimID != t.ClaimedBy {
			text = "released claim " + t.ClaimedBy
		}
		t.ClaimedBy, t.ClaimedAt = "", ""
		t.Status = "todo"
		t.AppendLog(tr.today(), text, actor(c))
		warnings = tr.pushIfFlagged(&t)
		if err := tr.Store.Write(&t); err != nil {
			return err
		}
		warnings = append(warnings, tr.commit(id+": release")...)
		return nil
	})
	return warnings, err
}
