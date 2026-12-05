package service

import (
	"context"
	"log"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"study.com/v1/internal/dto"
)

// GET /me/timetable cache lịch lặp tuần của từng người (myWeeklyTimetable, khoá timetable:user:<id>[:personal|:org:<orgID>], TTL
// scheduleCacheTTL). Mọi thay đổi làm đổi tập lớp hoặc lịch của một người phải xoá các khoá này, nếu không người đó thấy lịch cũ
// tới 15 phút (học viên vừa bị gỡ khỏi lớp vẫn thấy lịch lớp, học viên mới vào chưa thấy). Cache chỉ chứa dòng lịch lặp: người
// dạy thay và tên giảng viên gắn SAU khi đọc cache nên đổi người dạy thay không cần xoá gì.

// timetableCacheKeys: các khoá cache của userID có thể chứa lớp thuộc tổ chức orgID (nil = lớp cá nhân): khoá không lọc và khoá
// của đúng bộ lọc chứa lớp đó (:org:<orgID> hoặc :personal). Bộ lọc tổ chức khác không thể chứa lớp này nên không cần xoá.
func timetableCacheKeys(userID uuid.UUID, orgID *uuid.UUID) []string {
	filter := dto.TimetableOrgFilter{OrganizationID: orgID, PersonalOnly: orgID == nil}
	base := timetableCachePrefix + userID.String()
	return []string{base, base + filter.CacheSuffix()}
}

// invalidateUserTimetables xoá cache thời khoá biểu của userIDs liên quan tới một lớp thuộc tổ chức orgID. rdb nil = không có
// cache. Lỗi xoá chỉ ghi log: cache tự hết hạn sau scheduleCacheTTL.
func invalidateUserTimetables(ctx context.Context, rdb *redis.Client, orgID *uuid.UUID, userIDs ...uuid.UUID) {
	if rdb == nil || len(userIDs) == 0 {
		return
	}
	keys := make([]string, 0, 2*len(userIDs))
	for _, id := range userIDs {
		keys = append(keys, timetableCacheKeys(id, orgID)...)
	}
	if err := rdb.Del(ctx, keys...).Err(); err != nil {
		log.Printf("[TimetableCache] xoá cache lịch của %d người: %v", len(userIDs), err)
	}
}
