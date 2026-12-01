package app

import (
	"reflect"
	"testing"

	"study.com/v1/internal/config"
	"study.com/v1/internal/database"
	"study.com/v1/internal/socket"
	"study.com/v1/internal/testutil/pgtest"
)

// Luật hiển thị tên tác giả chỉ có tác dụng khi InitServices nối nguồn cài đặt vào DiscussionService và ReviewService: field
// nil nghĩa là mọi tác giả hiện họ tên thật, bất kể đã chọn ẩn danh.
func TestInitServices_AuthorNamePrivacyIsWired(t *testing.T) {
	db := pgtest.IsolatedSchema(t, database.Migrate)
	svcs := InitServices(&Resources{DB: db, Config: &config.Config{}}, InitRepositories(db), socket.NewNotifier(socket.NewHub()), nil)
	for name, v := range map[string]any{"DiscussionService": svcs.Discussion, "ReviewService": svcs.Review} {
		if reflect.ValueOf(v).Elem().FieldByName("authorDisplays").IsNil() {
			t.Errorf("%s.authorDisplays chưa được nối (nil)", name)
		}
	}
}
