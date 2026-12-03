package service

// Hoá đơn phí sàn đi chung đường thanh toán QR: trả xong báo qua PaymentCompletionNotifier (socket payment_status loại
// platform_fee_invoice + thông báo in-app payment_success, đúng một lần), và job đối chiếu chung
// (PaymentService.RunReconcileSweep) quét luôn hoá đơn phí sàn — không còn job 5 phút riêng.

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"study.com/v1/internal/model"
)

func TestPlatformFee_PaidInvoiceNotifiesThroughSharedPaymentNotifierOnce(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	teacher := f.user("pf-shared-notify")
	owner := PlatformFeeOwner{Type: model.PlatformFeeTargetTeacher, ID: teacher.ID}
	pusher, sender := &fakePaymentPusher{}, &fakeNotificationSender{}
	f.svc.SetCompletionNotifier(NewPaymentCompletionNotifier(pusher, sender))
	tier := f.tier(model.PlatformFeeTargetTeacher)
	f.assign(model.PlatformFeeTargetTeacher, teacher.ID, tier.ID, nil)
	inv, err := f.svc.CreateInvoice(ctx, owner, teacher.ID, model.PlatformFeePeriodMonthly)
	if err != nil {
		t.Fatalf("hoá đơn: %v", err)
	}
	f.bank.pay(inv.PaymentCode, "PF-SH-"+uuid.NewString()[:8], "500000", f.now)

	// Job chung ghi nhận (không ai bấm kiểm tra), rồi đối tác bấm kiểm tra: chỉ một lần báo.
	f.svc.ReconcilePendingInvoices(ctx, f.now)
	if _, err := f.svc.VerifyMyInvoice(ctx, owner, inv.ID); err != nil {
		t.Fatalf("kiểm tra lại: %v", err)
	}
	events := pusher.to(teacher.ID, inv.ID)
	if len(events) != 1 || events[0].ReferenceType != PaymentKindPlatformFeeInvoice || events[0].Status != "completed" ||
		events[0].Amount != "500000" || events[0].OrderID != "" {
		t.Fatalf("socket payment_status của hoá đơn phí sàn: %+v", events)
	}
	if len(sender.sent) != 1 || sender.sent[0].NotificationType != "payment_success" ||
		*sender.sent[0].ReferenceType != PaymentKindPlatformFeeInvoice || *sender.sent[0].ReferenceID != inv.ID {
		t.Fatalf("thông báo in-app: %+v", sender.sent)
	}
}

func TestPlatformFee_SharedReconcileSweepRunsPlatformFeeSweep(t *testing.T) {
	calls := 0
	payments := &PaymentService{}
	payments.SetPlatformFeeSweep(func(context.Context, time.Time) PlatformFeeSweepResult {
		calls++
		return PlatformFeeSweepResult{}
	})
	if err := payments.RunReconcileSweep(context.Background()); err != nil {
		t.Fatalf("RunReconcileSweep: %v", err)
	}
	if calls != 1 {
		t.Fatalf("job đối chiếu chung phải quét hoá đơn phí sàn đúng một lần mỗi lượt, gọi %d", calls)
	}
}

// Hoá đơn của trung tâm: báo cho mọi ORG_OWNER đang hoạt động của tổ chức, mỗi người đúng một lần; thành viên vai khác
// và chủ đã bị gỡ (inactive) không nhận.
func TestPlatformFee_OrgInvoicePaidNotifiesActiveOrgOwners(t *testing.T) {
	f := newPFFixture(t)
	ctx := context.Background()
	org := model.Organization{Name: "QA PF notify " + uuid.NewString()[:8]}
	if err := f.db.Create(&org).Error; err != nil {
		t.Fatalf("tạo tổ chức: %v", err)
	}
	ownerRole := model.Role{Name: "ORG_OWNER", OrganizationID: &org.ID, Status: "active"}
	memberRole := model.Role{Name: "ORG_MEMBER_" + uuid.NewString()[:6], OrganizationID: &org.ID, Status: "active"}
	for _, r := range []*model.Role{&ownerRole, &memberRole} {
		if err := f.db.Create(r).Error; err != nil {
			t.Fatalf("tạo role: %v", err)
		}
	}
	ownerA, ownerB, member, removed := f.user("pf-org-owner-a"), f.user("pf-org-owner-b"), f.user("pf-org-member"), f.user("pf-org-removed")
	for _, g := range []struct {
		user   model.User
		role   model.Role
		status string
	}{{ownerA, ownerRole, model.UserOrgRoleStatusActive}, {ownerB, ownerRole, model.UserOrgRoleStatusActive},
		{member, memberRole, model.UserOrgRoleStatusActive}, {removed, ownerRole, model.UserOrgRoleStatusInactive}} {
		if err := f.db.Create(&model.UserOrganizationRole{UserID: g.user.ID, RoleID: g.role.ID, OrganizationID: org.ID, Status: g.status}).Error; err != nil {
			t.Fatalf("gán vai: %v", err)
		}
	}
	pusher, sender := &fakePaymentPusher{}, &fakeNotificationSender{}
	f.svc.SetCompletionNotifier(NewPaymentCompletionNotifier(pusher, sender))
	tier := f.tier(model.PlatformFeeTargetOrg)
	f.assign(model.PlatformFeeTargetOrg, org.ID, tier.ID, nil)
	owner := PlatformFeeOwner{Type: model.PlatformFeeTargetOrg, ID: org.ID}
	inv, err := f.svc.CreateInvoice(ctx, owner, ownerA.ID, model.PlatformFeePeriodMonthly)
	if err != nil {
		t.Fatalf("hoá đơn: %v", err)
	}
	f.bank.pay(inv.PaymentCode, "PF-ORG-"+uuid.NewString()[:8], inv.Amount.String(), f.now)
	f.svc.ReconcilePendingInvoices(ctx, f.now)
	if _, err := f.svc.VerifyMyInvoice(ctx, owner, inv.ID); err != nil {
		t.Fatalf("kiểm tra lại: %v", err)
	}
	for _, u := range []model.User{ownerA, ownerB} {
		if ev := pusher.to(u.ID, inv.ID); len(ev) != 1 || ev[0].ReferenceType != PaymentKindPlatformFeeInvoice {
			t.Errorf("chủ trung tâm %s: %d sự kiện socket, muốn 1: %+v", u.Email, len(ev), ev)
		}
	}
	for _, u := range []model.User{member, removed} {
		if ev := pusher.to(u.ID, inv.ID); len(ev) != 0 {
			t.Errorf("%s không phải chủ đang hoạt động nhưng nhận %d sự kiện", u.Email, len(ev))
		}
	}
	got := map[uuid.UUID]int{}
	for _, n := range sender.sent {
		for _, id := range n.UserIDs {
			got[id]++
		}
	}
	if got[ownerA.ID] != 1 || got[ownerB.ID] != 1 || got[member.ID] != 0 || got[removed.ID] != 0 {
		t.Fatalf("thông báo in-app theo người nhận: %v", got)
	}
}
