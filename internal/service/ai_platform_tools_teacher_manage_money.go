package service

import (
	"context"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/repository"
)

// Ví, phí sàn, cuộc thi và thống kê của CHÍNH giảng viên đang chat. Không có thông tin ngân hàng, email người mua hay mã thanh toán.

const (
	aiManageRecentTransactions = 5
	aiManageRecentInvoices     = 3
)

type aiManageWallet interface {
	GetTeacherWallet(ctx context.Context, teacherID uuid.UUID) (*dto.TeacherWalletResponse, error)
	GetTeacherTransactions(ctx context.Context, teacherID uuid.UUID, filter repository.TeacherTransactionFilter, page, limit int) (*dto.TeacherTransactionListResponse, error)
}

type aiManageFees interface {
	My(ctx context.Context, owner PlatformFeeOwner) (*dto.PlatformFeeMyResponse, error)
	MyInvoices(ctx context.Context, owner PlatformFeeOwner, status string, page, pageSize int) (*dto.PlatformFeeInvoiceListResponse, error)
}

type aiManageContests interface {
	ListManage(ctx context.Context, actor *ContestActor, q ContestListQuery) (*dto.ContestPage[dto.ContestManageDTO], error)
}

type aiManageAnalytics interface {
	GetLivestreamAnalytics(ctx context.Context, sessionID, actorUserID uuid.UUID, isAdmin bool) (*dto.AnalyticsResponseDTO, error)
	GetParticipantAnalytics(ctx context.Context, sessionID, actorUserID uuid.UUID, isAdmin bool) (*dto.ParticipantAnalyticsDTO, error)
	GetAssignmentAnalytics(ctx context.Context, assignmentID, actorUserID uuid.UUID, isAdmin bool) (*dto.AssignmentAnalyticsDTO, error)
}

// toolMyWallet: số dư, tổng thu, đã rút, đang chờ rút, các giao dịch gần đây và tình trạng phí sàn của giảng viên.
func (s *AIPlatformToolService) toolMyWallet(ctx context.Context, actor AIActor, _ aiToolArgs) (interface{}, error) {
	if s.manage.Wallet == nil {
		return nil, errAIToolDependency
	}
	w, err := s.manage.Wallet.GetTeacherWallet(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	out := map[string]interface{}{"wallet": map[string]interface{}{
		"currency": w.Currency, "total_earnings": w.TotalEarnings, "total_paid_out": w.TotalPaidOut, "available_balance": w.AvailBalance,
		"pending_withdrawal": w.PendingWithdrawal, "min_withdrawal_amount": w.MinWithdrawalAmount, "has_open_withdrawal": w.HasOpenWithdrawal,
		"order_count": w.OrderCount,
	}}
	if tx, err := s.manage.Wallet.GetTeacherTransactions(ctx, actor.UserID, repository.TeacherTransactionFilter{}, 1, aiManageRecentTransactions); err == nil {
		rows := make([]map[string]interface{}, 0, len(tx.Transactions))
		for _, t := range tx.Transactions {
			rows = append(rows, map[string]interface{}{"direction": t.Direction, "entry_type": t.EntryType, "course_name": t.CourseName, "amount": t.Amount,
				"platform_fee": t.PlatformFee, "net_amount": t.NetAmount, "status": t.Status, "occurred_at": t.OccurredAt.Format(time.RFC3339)})
		}
		out["recent_transactions"] = rows
	}
	if fee := s.platformFeeSummary(ctx, actor); fee != nil {
		out["platform_fee"] = fee
	}
	return out, nil
}

// platformFeeSummary: gói phí sàn đang áp dụng và vài hoá đơn gần nhất; nil khi dịch vụ chưa nối hoặc lỗi (không làm hỏng cả ví).
func (s *AIPlatformToolService) platformFeeSummary(ctx context.Context, actor AIActor) map[string]interface{} {
	if s.manage.Fees == nil {
		return nil
	}
	owner, err := ResolvePlatformFeeOwner(actor.Role, actor.UserID, nil)
	if err != nil {
		return nil
	}
	my, err := s.manage.Fees.My(ctx, owner)
	if err != nil {
		return nil
	}
	out := map[string]interface{}{"enforced": my.Enforced}
	if sub := my.Subscription; sub != nil {
		out["period"], out["status"], out["locked"], out["paid_until"] = sub.Period, sub.Status, sub.Locked, sub.PaidUntil.Format(aiToolDateLayout)
		out["days_left"], out["pending_invoices"] = sub.DaysLeft, sub.PendingInvoices
		if sub.Tier != nil {
			out["tier_name"] = sub.Tier.Name
		}
		if list, err := s.manage.Fees.MyInvoices(ctx, owner, "", 1, aiManageRecentInvoices); err == nil {
			rows := make([]map[string]interface{}, 0, len(list.Items))
			for _, inv := range list.Items {
				rows = append(rows, map[string]interface{}{"period": inv.Period, "tier_name": inv.TierName, "amount": inv.Amount, "currency": inv.Currency, "status": inv.Status})
			}
			out["recent_invoices"] = rows
		}
	}
	return out
}

// toolMyContests: cuộc thi do chính giảng viên tạo (nháp, chờ duyệt, đang diễn ra, đã kết thúc).
func (s *AIPlatformToolService) toolMyContests(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.manage.Contests == nil {
		return nil, errAIToolDependency
	}
	q := ContestListQuery{Status: args.str("status"), Page: 1, Limit: aiManageListLimit}
	page, err := s.manage.Contests.ListManage(ctx, &ContestActor{UserID: actor.UserID, ActiveRole: actor.Role}, q)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]interface{}, 0, len(page.Items))
	for _, c := range page.Items {
		rows = append(rows, map[string]interface{}{"contest_id": c.ID, "slug": c.Slug, "title": c.Title, "type": c.Type, "status": c.Status, "phase": c.Phase,
			"start_time": c.StartTime.Format(time.RFC3339), "end_time": c.EndTime.Format(time.RFC3339), "participant_count": c.ParticipantCount,
			"max_participants": c.MaxParticipants, "question_count": c.QuestionCount, "is_public": c.IsPublic})
	}
	return map[string]interface{}{"contests": rows, "total": page.TotalCount}, nil
}

// toolTeacherAnalytics: số liệu một buổi livestream (session_id) hoặc một bài tập (assignment_id) do giảng viên quản lý.
func (s *AIPlatformToolService) toolTeacherAnalytics(ctx context.Context, actor AIActor, args aiToolArgs) (interface{}, error) {
	if s.manage.Analytics == nil {
		return nil, errAIToolDependency
	}
	if args.str("session_id") != "" {
		id, err := args.id("session_id", "buổi livestream")
		if err != nil {
			return nil, err
		}
		stream, err := s.manage.Analytics.GetLivestreamAnalytics(ctx, id, actor.UserID, false)
		if err != nil {
			return nil, err
		}
		out := map[string]interface{}{"kind": "livestream", "livestream": map[string]interface{}{"session_id": stream.SessionID,
			"peak_viewers": stream.PeakViewers, "total_viewers": stream.TotalViewers, "total_messages": stream.TotalMessages,
			"avg_watch_time_secs": stream.AvgWatchTimeSecs}}
		if people, err := s.manage.Analytics.GetParticipantAnalytics(ctx, id, actor.UserID, false); err == nil && people != nil {
			out["participants"] = map[string]interface{}{"active_count": people.ActiveCount, "total_joined": people.TotalJoined, "by_role": people.ByRole}
		}
		return out, nil
	}
	id, err := args.id("assignment_id", "bài tập")
	if err != nil {
		return nil, aiToolErr(AIToolInvalidArgs, "Cần `session_id` (buổi livestream) hoặc `assignment_id` (bài tập).")
	}
	stats, err := s.manage.Analytics.GetAssignmentAnalytics(ctx, id, actor.UserID, false)
	if err != nil {
		return nil, err
	}
	return map[string]interface{}{"kind": "assignment", "assignment": map[string]interface{}{"assignment_id": stats.AssignmentID,
		"total_submissions": stats.TotalSubmissions, "accepted_count": stats.AcceptedCount, "acceptance_rate": stats.AcceptanceRate,
		"avg_execution_time": stats.AvgExecutionTime, "avg_memory_used": stats.AvgMemoryUsed, "difficulty": stats.Difficulty, "success_rate_by_level": stats.SuccessRateByLevel}}, nil
}
