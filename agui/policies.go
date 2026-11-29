package agui

import "sync"

// Policies is the approval policy in force per conversation. The process
// default is what the server was started with; a thread overrides it until it
// is changed again, so switching one conversation to auto never approves the
// tool calls of another one running beside it.
//
// The policy is read at every tool call, not once per run: a change applies to
// the next call, exactly like the terminal's ctrl+o switch.
type Policies struct {
	mu      sync.RWMutex
	def     string
	threads map[string]string
}

// NewPolicies builds the store with a process default ("auto" or "deny";
// anything else is the safe "deny").
func NewPolicies(def string) *Policies {
	return &Policies{def: normalizePolicy(def), threads: map[string]string{}}
}

// Policy returns the policy in force for a thread.
func (p *Policies) Policy(threadID string) string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if policy, ok := p.threads[threadID]; ok {
		return policy
	}
	return p.def
}

// Set changes a thread's policy and returns the value in force. An empty
// thread id changes the process default, which is what a new conversation
// starts from.
func (p *Policies) Set(threadID, policy string) string {
	policy = normalizePolicy(policy)
	p.mu.Lock()
	defer p.mu.Unlock()
	if threadID == "" {
		p.def = policy
		return policy
	}
	p.threads[threadID] = policy
	return policy
}

// Auto reports whether the thread approves tool calls without asking.
func (p *Policies) Auto(threadID string) bool {
	return p.Policy(threadID) == "auto"
}

func normalizePolicy(policy string) string {
	if policy == "auto" {
		return "auto"
	}
	return "deny"
}
