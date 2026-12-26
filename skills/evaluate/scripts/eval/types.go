package main

type Metric struct {
	Name      string `json:"name"`
	Direction string `json:"direction"`
	Mode      string `json:"mode"`
	MinGain   string `json:"min_gain,omitempty"`
	MaxLoss   string `json:"max_loss,omitempty"`
}

type Case struct {
	ID     string `json:"id"`
	Prompt string `json:"prompt"`
}

type Plan struct {
	Policy  *PolicyRef `json:"policy,omitempty"`
	ID      string     `json:"id"`
	Project string     `json:"project"`
	Goal    string     `json:"goal"`
	Cases   []Case     `json:"cases"`
	Holdout int        `json:"holdout"`
	Metrics []Metric   `json:"metrics"`
	Checks  []string   `json:"checks,omitempty"`
	Tags    []string   `json:"tags,omitempty"`
}

type Benchmark struct {
	Plan    Plan     `json:"plan"`
	Hidden  []string `json:"hidden"`
	Created string   `json:"created"`
}

type Pair struct {
	Before string `json:"before"`
	After  string `json:"after"`
}

type Row struct {
	ID     string          `json:"id"`
	Values map[string]Pair `json:"values"`
}

type Trial struct {
	ID          string          `json:"id"`
	Benchmark   string          `json:"benchmark"`
	PlanHash    string          `json:"plan_hash"`
	Candidate   string          `json:"candidate"`
	Baseline    string          `json:"baseline"`
	Evidence    string          `json:"evidence"`
	Rows        []Row           `json:"rows,omitempty"`
	Checks      map[string]bool `json:"checks,omitempty"`
	Independent bool            `json:"independent"`
	Exposed     bool            `json:"exposed"`
	Policy      *PolicyRef      `json:"policy,omitempty"`
}

type Finding struct {
	Metric string   `json:"metric"`
	Gain   string   `json:"gain"`
	Unit   string   `json:"unit"`
	Passed bool     `json:"passed"`
	Losses []string `json:"losses,omitempty"`
}

type Decision struct {
	Verdict  string    `json:"verdict"`
	Reasons  []string  `json:"reasons,omitempty"`
	Findings []Finding `json:"findings,omitempty"`
}

type Record struct {
	Trial    Trial    `json:"trial"`
	Decision Decision `json:"decision"`
	Created  string   `json:"created"`
}
