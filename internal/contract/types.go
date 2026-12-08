package contract

// Verdict — ответ ревьюера, schemas/verdict.json.
type Verdict struct {
	Verdict  string   `json:"verdict"` // approve | request_changes
	Summary  string   `json:"summary"`
	Changes  []Change `json:"changes"`
	Previous []Prev   `json:"previous"`
	Issues   []Issue  `json:"issues"`
}

type Change struct {
	What  string `json:"what"`
	Basis string `json:"basis"` // task | fix | none
	Risk  string `json:"risk"`  // safe | unsafe | unknown
	Why   string `json:"why"`
}

type Prev struct {
	ID      string `json:"id"`
	Status  string `json:"status"` // fixed | still_open | explanation_accepted | still_disputed
	Comment string `json:"comment"`
}

type Issue struct {
	Kind         string `json:"kind"` // bug | unasked | convention
	Severity     string `json:"severity"`
	File         string `json:"file"`
	Line         int    `json:"line"`
	Title        string `json:"title"`
	Rationale    string `json:"rationale"`
	SuggestedFix string `json:"suggested_fix"`
}

// UnaskedGap — сколько изменений с основанием none остались без замечания unasked.
func (v Verdict) UnaskedGap() int {
	none, unasked := 0, 0
	for _, c := range v.Changes {
		if c.Basis == "none" {
			none++
		}
	}
	for _, i := range v.Issues {
		if i.Kind == "unasked" {
			unasked++
		}
	}
	return none - unasked
}

// Report — ответ писаря, schemas/round.json. Вопрос вплетён в отчёт: question не null — это вопрос.
type Report struct {
	Summary     string     `json:"summary"`
	Ready       bool       `json:"ready"`
	Assumptions []string   `json:"assumptions"`
	Fixes       []Ref      `json:"fixes"`
	Declined    []Declined `json:"declined"`
	Question    *Question  `json:"question"`
}

type Ref struct {
	ID   string `json:"id"`
	What string `json:"what"`
}

type Declined struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

type Question struct {
	Text       string   `json:"text"`
	WhyBlocked string   `json:"why_blocked"`
	Options    []string `json:"options"`
}
