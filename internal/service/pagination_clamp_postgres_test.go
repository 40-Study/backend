package service

// GET /absence-requests?page_size=100 từng chỉ trả 20 dòng (page_size > 50 rơi về mặc định 20) và không báo gì,
// nên client tưởng đã đủ và bỏ sót đơn. Nay page_size lớn hơn tối đa bị kẹp về 50. Postgres thật qua service.

import (
	"context"
	"testing"
)

func TestAbsenceRequestList_PageSizeLonBiKepVe50KhongVe20_Postgres(t *testing.T) {
	f := newAbsenceFx(t)
	const n = 25
	for i := 0; i < n; i++ {
		s := f.newSession(f.class, 10+i)
		if _, err := f.create(s.ID); err != nil {
			t.Fatalf("tạo đơn %d: %v", i, err)
		}
	}

	cases := []struct{ pageSize, wantPageSize, wantItems int }{
		{100, 50, n}, // trước đây: page_size 20, 20 dòng
		{0, 20, 20},  // thiếu: mặc định 20
		{10, 10, 10},
	}
	for _, c := range cases {
		list, err := f.svc.ListForChild(f.ctx, f.parent.ID, f.child.ID, "", 1, c.pageSize)
		if err != nil {
			t.Fatalf("ListForChild page_size=%d: %v", c.pageSize, err)
		}
		if list.PageSize != c.wantPageSize || len(list.Items) != c.wantItems || list.Total != n {
			t.Errorf("page_size=%d: nhận page_size=%d items=%d total=%d, muốn page_size=%d items=%d total=%d",
				c.pageSize, list.PageSize, len(list.Items), list.Total, c.wantPageSize, c.wantItems, n)
		}
	}
}

// Danh sách phân trang qua ApplyPagination phải báo page/limit ĐÃ DÙNG, không phải giá trị client xin: limit=500
// trước đây trả về "limit": 500 trong khi truy vấn chỉ lấy 100 dòng.
func TestGroupList_MetadataBaoPageSizeDaKep_Postgres(t *testing.T) {
	e := newS6GroupEnv(t)
	cases := []struct{ page, limit, wantPage, wantLimit int }{
		{1, 500, 1, 100},
		{0, 0, 1, 20},
		{2, 30, 2, 30},
	}
	for _, c := range cases {
		list, err := e.groups.ListGroups(context.Background(), nil, "", "", c.page, c.limit)
		if err != nil {
			t.Fatalf("ListGroups(%d, %d): %v", c.page, c.limit, err)
		}
		if list.Page != c.wantPage || list.Limit != c.wantLimit {
			t.Errorf("ListGroups(page=%d, limit=%d) báo page=%d limit=%d, muốn page=%d limit=%d",
				c.page, c.limit, list.Page, list.Limit, c.wantPage, c.wantLimit)
		}
	}
}
