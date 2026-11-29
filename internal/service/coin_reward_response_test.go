package service

import (
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

// GET/POST/PATCH /api/admin/coin-rewards đều trả qua toCoinRewardResponse: admin phải thấy món đang tắt là tắt
// (trước đây field bị bỏ nên mọi món đều trông như đang bật).
func TestToCoinRewardResponse_CarriesIsActive(t *testing.T) {
	for _, active := range []bool{true, false} {
		r := model.CoinReward{VoucherID: uuid.New(), Title: "Giảm 20k", CoinCost: 100, IsActive: active}
		r.ID = uuid.New()
		raw, err := json.Marshal(toCoinRewardResponse(&r))
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var body map[string]interface{}
		_ = json.Unmarshal(raw, &body)
		if got, ok := body["is_active"].(bool); !ok || got != active {
			t.Fatalf("is_active = %v (có mặt: %v), muốn %v; body %s", body["is_active"], ok, active, raw)
		}
	}
}
