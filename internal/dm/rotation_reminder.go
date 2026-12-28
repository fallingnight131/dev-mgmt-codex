package dm

// Only decode retired CLI inputs. Older clients may retry an outstanding
// choice after an upgrade. Nothing here observes turns or changes ownership.
type turnSample struct {
	ID          string   `json:"id"`
	Tools       int      `json:"tools"`
	ToolCallIDs []string `json:"tool_call_ids,omitempty"`
	Characters  int      `json:"output_chars"`
	Images      int      `json:"images"`
	Compactions int      `json:"compactions"`
}
type rotationCheck struct {
	Session    string       `json:"session"`
	PromptTurn string       `json:"prompt_turn"`
	After      string       `json:"after"`
	Backfill   bool         `json:"backfill"`
	Turns      []turnSample `json:"turns"`
	Complete   bool         `json:"complete"`
	Milestone  string       `json:"milestone"`
	Signals    []string     `json:"signals"`
	Busy       string       `json:"busy"`
	Manual     bool         `json:"manual"`
}

type rotationDecision struct {
	Session    string `json:"session"`
	PromptTurn string `json:"prompt_turn"`
	Revision   int    `json:"revision"`
	Stage      int    `json:"stage"`
	Choice     string `json:"choice"`
	Confirm    bool   `json:"confirm"`
}

func decideRotation(w *workspace, a rotationDecision) (any, error) {
	return checkRotation(w, rotationCheck{Session: a.Session})
}
