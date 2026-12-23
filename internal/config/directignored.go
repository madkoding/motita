package config

import "log/slog"

// IgnoredInDirect are the settings of c that differ from the default and that direct mode
// (agent.direct) does not read: they belong to the phases it does not have.
func (c Config) IgnoredInDirect() []string {
	def := Default()
	// The synthesis writes the report of a direct run too.
	def.Prompts.Synthesize = c.Prompts.Synthesize
	var ignored []string
	for _, k := range []struct {
		name string
		set  bool
	}{
		{"agent.subtask_depth", c.Agent.SubtaskDepth != def.Agent.SubtaskDepth},
		{"agent.subtask_retries", c.Agent.SubtaskRetries != def.Agent.SubtaskRetries},
		{"agent.criteria_audit", c.Agent.CriteriaAudit != def.Agent.CriteriaAudit},
		{"agent.assume_first", c.Agent.AssumeFirst != def.Agent.AssumeFirst},
		{"agent.quick_plan", c.Agent.QuickPlan != def.Agent.QuickPlan},
		{"prompts", c.Prompts != def.Prompts},
	} {
		if k.set {
			ignored = append(ignored, k.name)
		}
	}
	return ignored
}

// warnIgnored says which settings of a loaded configuration have no effect, instead of leaving a
// person to wonder why a prompt they wrote changes nothing.
func (c Config) warnIgnored() {
	if ignored := c.IgnoredInDirect(); c.Agent.Direct && len(ignored) > 0 {
		slog.Warn("these settings have no effect in direct mode; set agent.direct: false to use them",
			"keys", ignored)
	}
}
