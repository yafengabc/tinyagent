package llm

type ModelInfo struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	OwnedBy string         `json:"owned_by"`
	API     map[string]any `json:"api"`
	Limit   struct {
		Context int `json:"context"`
		Output  int `json:"output"`
	} `json:"limit"`
	Cost struct {
		Text struct {
			Input struct {
				Price float64 `json:"price"`
				Cache struct {
					Read float64 `json:"read"`
				} `json:"cache"`
			} `json:"input"`
			Output struct {
				Price float64 `json:"price"`
			} `json:"output"`
		} `json:"text"`
	} `json:"cost"`
}
