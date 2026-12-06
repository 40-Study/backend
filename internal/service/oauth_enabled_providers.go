package service

import "sort"

// EnabledProviders trả về tên các provider OAuth đã cấu hình đủ (đã đăng ký lúc khởi động), sắp xếp theo tên.
// Web/app dùng danh sách này để chỉ hiện nút đăng nhập của provider dùng được, thay vì để người dùng bấm rồi nhận lỗi
// "unsupported provider".
func (s *OAuthService) EnabledProviders() []string {
	names := make([]string, 0, len(s.providers))
	for name := range s.providers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
