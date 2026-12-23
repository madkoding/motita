package agent

import "fmt"

// directRemindEvery is how many rounds pass between two reminders of the request. A short run never
// sees one.
const directRemindEvery = 12

// remind repeats the request after the last output of a long run, and asks where the work stands. The
// request is at the start of the conversation, a plan the person approved included, and everything the
// run read since then comes after it. The phased rounds end with the same three things (turnAnchor).
func (r *directRun) remind(outs []string) {
	if r.res.Attempts%directRemindEvery != 0 {
		return
	}
	where := "say in one line what of it is done and what is left"
	request := r.t.Description
	if plan, ok := FollowedPlan(request); ok {
		where = "say in one line which step of the approved plan you are on and which are left"
		request = plan
	}
	outs[len(outs)-1] += fmt.Sprintf("\n\n[Round %d. The request, so it stays in sight: %s\nBefore you go on, %s.]",
		r.res.Attempts, truncate(collapse(request), anchorRequest), where)
}
