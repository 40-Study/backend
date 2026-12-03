package service

// GET /absence-requests?page_size=100 từng chỉ trả 20 dòng (page_size > 50 rơi về mặc định 20) và không báo gì,
// nên client tưởng đã đủ và bỏ sót đơn. Nay page_size lớn hơn tối đa bị kẹp về 50. Postgres thật qua service.

import (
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
