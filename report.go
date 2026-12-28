package main

type Finding struct {
	ID      string `json:"id"`
	Level   string `json:"level"`
	Service string `json:"service,omitempty"`
	Message string `json:"message"`
	Advice  string `json:"advice,omitempty"`
}

type Change struct {
	Field  string `json:"field"`
	Detail string `json:"detail"`
}

// ServicePlan says what docker compose up would do with one service.
type ServicePlan struct {
	Name    string   `json:"name"`
	Action  string   `json:"action"`
	Changes []Change `json:"changes,omitempty"`
	Notes   []string `json:"notes,omitempty"`
}

type Summary struct {
	Blockers int            `json:"blockers"`
	Warnings int            `json:"warnings"`
	Passed   int            `json:"passed"`
	Actions  map[string]int `json:"actions,omitempty"`
}

type Report struct {
	Project  string        `json:"project,omitempty"`
	Services []ServicePlan `json:"services,omitempty"`
	Findings []Finding     `json:"findings"`
	Summary  Summary       `json:"summary"`
}

func (r *Report) add(id, level, service, message, advice string) {
	r.Findings = append(r.Findings, Finding{id, level, service, message, advice})
	switch level {
	case "blocker":
		r.Summary.Blockers++
	case "warning":
		r.Summary.Warnings++
	case "pass":
		r.Summary.Passed++
	}
}

func hasID(r Report, id string) bool {
	for _, f := range r.Findings {
		if f.ID == id {
			return true
		}
	}
	return false
}

func (r *Report) merge(other Report) {
	for _, f := range other.Findings {
		r.add(f.ID, f.Level, f.Service, f.Message, f.Advice)
	}
}
