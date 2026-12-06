package jev

import (
	"encoding/json"
	"fmt"
)

// Answer is one typed result, keyed by the question ID from the request.
// The concrete type always matches the question's type.
type Answer interface {
	answerType() string
}

// ChoiceAnswer selects the option with the highest probability.
// Probabilities sum to ~1; Confidence summarizes how peaked they are.
type ChoiceAnswer struct {
	Type          string             `json:"type"`
	Choice        string             `json:"choice"`
	Confidence    float64            `json:"confidence"`
	Probabilities map[string]float64 `json:"probabilities"`
}

func (a *ChoiceAnswer) answerType() string { return QuestionTypeChoice }

// ScoreAnswer rates the state on the requested rubric. Score is the
// probability-weighted mean of levels, so it can fall between integers.
// Legend repeats the requested criteria keyed by "0", "1", …
type ScoreAnswer struct {
	Type          string             `json:"type"`
	Score         float64            `json:"score"`
	Confidence    float64            `json:"confidence"`
	Legend        map[string]Content `json:"legend"`
	Probabilities map[string]float64 `json:"probabilities"`
}

func (a *ScoreAnswer) answerType() string { return QuestionTypeScore }

// NoulAnswer is the probability of a yes answer (0–1). No separate
// confidence: distance from 0.5 is the uncertainty signal.
type NoulAnswer struct {
	Type string  `json:"type"`
	Noul float64 `json:"noul"`
}

func (a *NoulAnswer) answerType() string { return QuestionTypeNoul }

// BoxCoordinates are the box edges as fractions of image height (Top,
// Bottom, measured from the top) and width (Left, Right, from the left).
type BoxCoordinates struct {
	Top    float64 `json:"top"`
	Bottom float64 `json:"bottom"`
	Left   float64 `json:"left"`
	Right  float64 `json:"right"`
}

// BoxAnswer locates the target in the request's image. Confidence is nil
// when the model does not provide it. A Box always returns a location, so
// pair with a Noul asking whether the target is in the image at all.
type BoxAnswer struct {
	Type       string         `json:"type"`
	Box        BoxCoordinates `json:"box"`
	Confidence *float64       `json:"confidence"`
}

func (a *BoxAnswer) answerType() string { return QuestionTypeBox }

// Usage counts billable input tokens for the request. Output tokens are
// currently free.
type Usage struct {
	InputTokens  int `json:"input_tokens"`
	OutputTokens int `json:"output_tokens"`
}

// SystemOneResponse is one evaluated request: the versioned model ID that
// answered, per-question answers, and token usage.
type SystemOneResponse struct {
	Model   string            `json:"model"`
	Answers map[string]Answer `json:"-"`
	Usage   Usage             `json:"usage"`

	// Grouped views into Answers, for typed access without a type switch.
	// Each entry is also present in Answers; entries are absent (not nil
	// placeholders) when the ID is missing or of a different type.
	Choices map[string]*ChoiceAnswer `json:"-"`
	Scores  map[string]*ScoreAnswer  `json:"-"`
	Nouls   map[string]*NoulAnswer   `json:"-"`
	Boxes   map[string]*BoxAnswer    `json:"-"`
}

type systemOneResponseWire struct {
	Model   string                     `json:"model"`
	Answers map[string]json.RawMessage `json:"answers"`
	Usage   Usage                      `json:"usage"`
}

// UnmarshalJSON decodes each answer by its "type" discriminator and fills
// the grouped views.
func (r *SystemOneResponse) UnmarshalJSON(data []byte) error {
	var wire systemOneResponseWire
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	r.Model = wire.Model
	r.Usage = wire.Usage
	r.Answers = make(map[string]Answer, len(wire.Answers))
	r.Choices = make(map[string]*ChoiceAnswer)
	r.Scores = make(map[string]*ScoreAnswer)
	r.Nouls = make(map[string]*NoulAnswer)
	r.Boxes = make(map[string]*BoxAnswer)
	for id, raw := range wire.Answers {
		var probe struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &probe); err != nil {
			return fmt.Errorf("jev: answer %q: %w", id, err)
		}
		var ans Answer
		switch probe.Type {
		case QuestionTypeChoice:
			var v ChoiceAnswer
			if err := json.Unmarshal(raw, &v); err != nil {
				return fmt.Errorf("jev: answer %q: %w", id, err)
			}
			ans = &v
			r.Choices[id] = &v
		case QuestionTypeScore:
			var v ScoreAnswer
			if err := json.Unmarshal(raw, &v); err != nil {
				return fmt.Errorf("jev: answer %q: %w", id, err)
			}
			ans = &v
			r.Scores[id] = &v
		case QuestionTypeNoul:
			var v NoulAnswer
			if err := json.Unmarshal(raw, &v); err != nil {
				return fmt.Errorf("jev: answer %q: %w", id, err)
			}
			ans = &v
			r.Nouls[id] = &v
		case QuestionTypeBox:
			var v BoxAnswer
			if err := json.Unmarshal(raw, &v); err != nil {
				return fmt.Errorf("jev: answer %q: %w", id, err)
			}
			ans = &v
			r.Boxes[id] = &v
		default:
			return fmt.Errorf("jev: answer %q: unknown type %q", id, probe.Type)
		}
		r.Answers[id] = ans
	}
	return nil
}

// MarshalJSON encodes the response back to the API's wire shape.
func (r *SystemOneResponse) MarshalJSON() ([]byte, error) {
	type plain SystemOneResponse
	raw := make(map[string]json.RawMessage, len(r.Answers))
	for id, ans := range r.Answers {
		b, err := json.Marshal(ans)
		if err != nil {
			return nil, err
		}
		raw[id] = b
	}
	return json.Marshal(struct {
		Model   string                     `json:"model"`
		Answers map[string]json.RawMessage `json:"answers"`
		Usage   Usage                      `json:"usage"`
		_       plain                      `json:"-"`
	}{Model: r.Model, Answers: raw, Usage: r.Usage})
}
