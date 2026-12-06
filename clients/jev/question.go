package jev

import "fmt"

// Question types accepted by POST /v1/systemone.
const (
	QuestionTypeChoice = "choice"
	QuestionTypeScore  = "score"
	QuestionTypeNoul   = "noul"
	QuestionTypeBox    = "box"
)

// Question is one judgment for Jev to make about the request's state.
// Build values with Noul, Choice, Score, and Box; the map key you file a
// question under is the ID its answer comes back under. IDs are for your
// code only — the model never sees them, so write the full question in
// instructions even when the ID looks self-explanatory.
type Question interface {
	questionKind() string
}

// NoulCriteria clarifies what counts as a yes or no answer. Optional;
// leave nil for a plain yes/no question.
type NoulCriteria struct {
	True  Content `json:"true,omitempty"`
	False Content `json:"false,omitempty"`
}

// NoulQuestion asks Jev to evaluate a yes/no question or statement and
// returns the probability the answer is yes (0–1).
type NoulQuestion struct {
	Type         string        `json:"type"`
	Instructions Content       `json:"instructions,omitempty"`
	Criteria     *NoulCriteria `json:"criteria,omitempty"`
}

func (q *NoulQuestion) questionKind() string { return QuestionTypeNoul }

// Noul asks a yes/no question. Near 1 is a strong yes, near 0 a strong no,
// near 0.5 is uncertain (equal probability, not a "medium" level).
func Noul(instructions Content) *NoulQuestion {
	return &NoulQuestion{Type: QuestionTypeNoul, Instructions: instructions}
}

// NoulWithCriteria asks a yes/no question with explicit definitions of what
// counts as yes (True) and no (False).
func NoulWithCriteria(instructions Content, criteria *NoulCriteria) *NoulQuestion {
	return &NoulQuestion{Type: QuestionTypeNoul, Instructions: instructions, Criteria: criteria}
}

// ChoiceQuestion selects one option from the defined set. Criteria maps
// option names (1–255) to descriptions; an empty description is interpreted
// by name alone. Always picks one — even when nothing fits — so pair with a
// companion Noul when the list may not cover every input.
type ChoiceQuestion struct {
	Type         string             `json:"type"`
	Instructions Content            `json:"instructions,omitempty"`
	Criteria     map[string]Content `json:"criteria"`
}

func (q *ChoiceQuestion) questionKind() string { return QuestionTypeChoice }

// Choice picks one option from a fixed set of named options.
func Choice(instructions Content, criteria map[string]Content) *ChoiceQuestion {
	return &ChoiceQuestion{Type: QuestionTypeChoice, Instructions: instructions, Criteria: criteria}
}

// ScoreQuestion rates the state on an ordered rubric. Each criteria entry's
// position is its score level starting at zero (1–10 levels).
type ScoreQuestion struct {
	Type         string    `json:"type"`
	Instructions Content   `json:"instructions,omitempty"`
	Criteria     []Content `json:"criteria"`
}

func (q *ScoreQuestion) questionKind() string { return QuestionTypeScore }

// Score rates the state along your ordered levels.
func Score(instructions Content, criteria []Content) *ScoreQuestion {
	return &ScoreQuestion{Type: QuestionTypeScore, Instructions: instructions, Criteria: criteria}
}

// BoxQuestion locates what its instructions describe in the request's image.
// Requires Jev 1.14+ and the images header (sent automatically).
type BoxQuestion struct {
	Type         string  `json:"type"`
	Instructions Content `json:"instructions,omitempty"`
}

func (q *BoxQuestion) questionKind() string { return QuestionTypeBox }

// Box locates the described target in the request's image.
func Box(instructions Content) *BoxQuestion {
	return &BoxQuestion{Type: QuestionTypeBox, Instructions: instructions}
}

// validateQuestions enforces the API's structural rules before any HTTP call.
func validateQuestions(questions map[string]Question) error {
	if len(questions) == 0 {
		return fmt.Errorf("jev: questions must not be empty")
	}
	for id, q := range questions {
		if id == "" {
			return fmt.Errorf("jev: question ID must not be empty")
		}
		if q == nil {
			return fmt.Errorf("jev: question %q is nil", id)
		}
		switch v := q.(type) {
		case *ChoiceQuestion:
			if len(v.Criteria) < 1 || len(v.Criteria) > 255 {
				return fmt.Errorf("jev: question %q: choice criteria must have 1–255 options, got %d", id, len(v.Criteria))
			}
		case *ScoreQuestion:
			if len(v.Criteria) < 1 || len(v.Criteria) > 10 {
				return fmt.Errorf("jev: question %q: score criteria must have 1–10 levels, got %d", id, len(v.Criteria))
			}
		case *NoulQuestion, *BoxQuestion:
			// No criteria cardinality rules.
		default:
			return fmt.Errorf("jev: question %q: unknown question type %T", id, q)
		}
	}
	return nil
}

// needsImagesHeader reports whether the request must carry the
// TypeSafe-Danger-Zone-Images header: any assets, or any Box question.
func needsImagesHeader(questions map[string]Question, assets []Image) bool {
	if len(assets) > 0 {
		return true
	}
	for _, q := range questions {
		if _, ok := q.(*BoxQuestion); ok {
			return true
		}
	}
	return false
}
