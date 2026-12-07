package database

import (
	"testing"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
	"study.com/v1/internal/testutil/pgtest"
)

// Chỉ tiêu đề có tiền tố "Buổi N" lặp cùng số buổi mới bị sửa; tiêu đề khác giữ nguyên; lần hai sửa 0 dòng.
func TestClassSessionRoomTitlePrefixBackfill_DedupesOnlyRepeatedPrefix(t *testing.T) {
	db := pgtest.IsolatedSchema(t, Migrate)
	host := backfillUser(t, db, "room-title")
	class := model.Class{Name: "Python", Status: "active"}
	if err := db.Create(&class).Error; err != nil {
		t.Fatalf("tạo lớp: %v", err)
	}
	add := func(title string) uuid.UUID {
		id := uuid.New()
		live := model.LivestreamSession{BaseModel: model.BaseModel{ID: id}, HostID: host, ClassID: class.ID, Title: title, RoomName: id.String(), Status: model.LivestreamStatusScheduled, MaxViewers: 10}
		if err := db.Create(&live).Error; err != nil {
			t.Fatalf("tạo phiên live: %v", err)
		}
		return id
	}
	titleOf := func(id uuid.UUID) string {
		var live model.LivestreamSession
		if err := db.Where("id = ?", id).Take(&live).Error; err != nil {
			t.Fatalf("đọc phiên live: %v", err)
		}
		return live.Title
	}
	cases := []struct{ in, want string }{
		{"Buổi 23: Buổi 23: groupby và bảng tổng hợp", "Buổi 23: groupby và bảng tổng hợp"},
		{"Buổi 42: Buổi 42 - Kiểm thử", "Buổi 42 - Kiểm thử"},
		{"Buổi 5: Buổi 6: khác số buổi", "Buổi 5: Buổi 6: khác số buổi"},
		{"Buổi 2: Buổi 23: số bắt đầu giống nhau", "Buổi 2: Buổi 23: số bắt đầu giống nhau"},
		{"Buổi 7: Pandas", "Buổi 7: Pandas"},
		{"Live chữa bài", "Live chữa bài"},
	}
	ids := make([]uuid.UUID, len(cases))
	for i, c := range cases {
		ids[i] = add(c.in)
	}
	fixed, err := backfillClassSessionRoomTitlePrefix(db)
	if err != nil {
		t.Fatalf("backfill: %v", err)
	}
	if fixed != 2 {
		t.Errorf("sửa %d dòng, muốn 2", fixed)
	}
	for i, c := range cases {
		if got := titleOf(ids[i]); got != c.want {
			t.Errorf("%q -> %q, muốn %q", c.in, got, c.want)
		}
	}
	if again, err := backfillClassSessionRoomTitlePrefix(db); err != nil || again != 0 {
		t.Errorf("lần hai sửa %d dòng (err=%v), muốn 0", again, err)
	}
}
