package service

import (
	"testing"

	"study.com/v1/internal/config"
)

func TestTokenLimitParamFollowsProvider(t *testing.T) {
	for base, want := range map[string]string{
		"https://api.openai.com/v1":                  "max_completion_tokens",
		" https://API.openai.com/v1/ ":               "max_completion_tokens",
		"https://viettelai.vn/model-as-a-service/v1": "max_tokens",
		"https://api.openai.com.example.vn/v1":       "max_tokens",
		"":                                           "max_tokens",
	} {
		s := NewOpenDesignService(&config.Config{ViettelAIBaseURL: base})
		if got := s.tokenLimitParam(); got != want {
			t.Errorf("%q: got %s, want %s", base, got, want)
		}
	}
}
