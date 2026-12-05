package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"study.com/v1/internal/apperr"
	"study.com/v1/internal/dto"
	"study.com/v1/internal/model"
)

// Ngưỡng cảnh báo học viên: 5 lớp chồng nhau, cấp dưới thắng — học viên trong lớp > lớp > tổ chức (chỉ lớp của tổ chức) >
// giảng viên > mặc định hệ thống. Quyết định 05/12: trên lớp của tổ chức, ngưỡng mặc định của TỔ CHỨC đè ngưỡng mặc định
// riêng của giảng viên chính (tổ chức đặt chuẩn chung cho lớp của mình); ghi đè cấp lớp / học viên vẫn cao nhất. Lớp cá nhân
// không có cấp tổ chức. Cấp "giảng viên" của một lớp là dòng của GIẢNG VIÊN CHÍNH lớp (teacher_classes.role = primary; lớp chưa có
// giảng viên chính thì người tạo lớp), vì lớp có nhiều giảng viên mà ngưỡng phải là một bộ duy nhất. Giảng viên khác
// của lớp vẫn sửa được ngưỡng cấp lớp/học viên.

// defaultAlertThresholds: mặc định đã chốt với chủ sản phẩm.
var defaultAlertThresholds = dto.EffectiveAlertThresholdsDTO{
	AbsentEnabled: true, AbsentConsecutive: 2,
	MissedEnabled: true, MissedConsecutive: 2,
	ScoreDropEnabled: true, ScoreDropPercent: 20, ScoreWindow: 3,
	InactiveEnabled: true, InactiveDays: 7,
	AINeedsAttentionEnabled: true,
	NoParentEnabled:         true,
}

// Nguồn của một giá trị ngưỡng (sources trong response).
const (
	thresholdSourceDefault = "default"
	thresholdSourceOrg     = model.AlertThresholdScopeOrg
	thresholdSourceTeacher = model.AlertThresholdScopeTeacher
	thresholdSourceClass   = model.AlertThresholdScopeClass
	thresholdSourceStudent = model.AlertThresholdScopeStudent
)

// InvalidAlertThresholdCode: một giá trị ngưỡng ngoài miền cho phép.
const InvalidAlertThresholdCode = "INVALID_ALERT_THRESHOLD"

// thresholdField mô tả một trường ngưỡng: tên JSON, cách đọc/ghi trên DTO giá trị, DTO hiệu lực và miền hợp lệ.
type thresholdField struct {
	name     string
	min, max int // 0,0 = trường bool
	getInt   func(v *dto.AlertThresholdValuesDTO) *int
	getBool  func(v *dto.AlertThresholdValuesDTO) *bool
	setInt   func(e *dto.EffectiveAlertThresholdsDTO, x int)
	setBool  func(e *dto.EffectiveAlertThresholdsDTO, x bool)
}

var thresholdFields = []thresholdField{
	{name: "absent_enabled", getBool: func(v *dto.AlertThresholdValuesDTO) *bool { return v.AbsentEnabled },
		setBool: func(e *dto.EffectiveAlertThresholdsDTO, x bool) { e.AbsentEnabled = x }},
	{name: "absent_consecutive", min: 1, max: 20, getInt: func(v *dto.AlertThresholdValuesDTO) *int { return v.AbsentConsecutive },
		setInt: func(e *dto.EffectiveAlertThresholdsDTO, x int) { e.AbsentConsecutive = x }},
	{name: "missed_enabled", getBool: func(v *dto.AlertThresholdValuesDTO) *bool { return v.MissedEnabled },
		setBool: func(e *dto.EffectiveAlertThresholdsDTO, x bool) { e.MissedEnabled = x }},
	{name: "missed_consecutive", min: 1, max: 20, getInt: func(v *dto.AlertThresholdValuesDTO) *int { return v.MissedConsecutive },
		setInt: func(e *dto.EffectiveAlertThresholdsDTO, x int) { e.MissedConsecutive = x }},
	{name: "score_drop_enabled", getBool: func(v *dto.AlertThresholdValuesDTO) *bool { return v.ScoreDropEnabled },
		setBool: func(e *dto.EffectiveAlertThresholdsDTO, x bool) { e.ScoreDropEnabled = x }},
	{name: "score_drop_percent", min: 5, max: 100, getInt: func(v *dto.AlertThresholdValuesDTO) *int { return v.ScoreDropPercent },
		setInt: func(e *dto.EffectiveAlertThresholdsDTO, x int) { e.ScoreDropPercent = x }},
	{name: "score_window", min: 2, max: 10, getInt: func(v *dto.AlertThresholdValuesDTO) *int { return v.ScoreWindow },
		setInt: func(e *dto.EffectiveAlertThresholdsDTO, x int) { e.ScoreWindow = x }},
	{name: "inactive_enabled", getBool: func(v *dto.AlertThresholdValuesDTO) *bool { return v.InactiveEnabled },
		setBool: func(e *dto.EffectiveAlertThresholdsDTO, x bool) { e.InactiveEnabled = x }},
	{name: "inactive_days", min: 2, max: 60, getInt: func(v *dto.AlertThresholdValuesDTO) *int { return v.InactiveDays },
		setInt: func(e *dto.EffectiveAlertThresholdsDTO, x int) { e.InactiveDays = x }},
	{name: "ai_needs_attention_enabled", getBool: func(v *dto.AlertThresholdValuesDTO) *bool { return v.AINeedsAttentionEnabled },
		setBool: func(e *dto.EffectiveAlertThresholdsDTO, x bool) { e.AINeedsAttentionEnabled = x }},
	{name: "no_parent_enabled", getBool: func(v *dto.AlertThresholdValuesDTO) *bool { return v.NoParentEnabled },
		setBool: func(e *dto.EffectiveAlertThresholdsDTO, x bool) { e.NoParentEnabled = x }},
}

// validateAlertThresholds: mọi giá trị số phải nằm trong miền. Nơi kiểm DUY NHẤT (DTO không có tag validate miền), nên
// mọi giá trị ngoài miền đều trả 400 INVALID_ALERT_THRESHOLD kèm field/min/max.
func validateAlertThresholds(v dto.AlertThresholdValuesDTO) error {
	for _, f := range thresholdFields {
		if f.getInt == nil {
			continue
		}
		if x := f.getInt(&v); x != nil && (*x < f.min || *x > f.max) {
			return apperr.BadRequestCode(InvalidAlertThresholdCode,
				fmt.Sprintf("Giá trị %s phải trong khoảng %d-%d.", f.name, f.min, f.max)).
				WithFields(map[string]any{"field": f.name, "min": f.min, "max": f.max})
		}
	}
	return nil
}

func thresholdValuesOf(row *model.StudentAlertThreshold) dto.AlertThresholdValuesDTO {
	if row == nil {
		return dto.AlertThresholdValuesDTO{}
	}
	return dto.AlertThresholdValuesDTO{
		AbsentEnabled: row.AbsentEnabled, AbsentConsecutive: row.AbsentConsecutive,
		MissedEnabled: row.MissedEnabled, MissedConsecutive: row.MissedConsecutive,
		ScoreDropEnabled: row.ScoreDropEnabled, ScoreDropPercent: row.ScoreDropPercent, ScoreWindow: row.ScoreWindow,
		InactiveEnabled: row.InactiveEnabled, InactiveDays: row.InactiveDays,
		AINeedsAttentionEnabled: row.AINeedsAttentionEnabled, NoParentEnabled: row.NoParentEnabled,
	}
}

func applyThresholdValues(row *model.StudentAlertThreshold, v dto.AlertThresholdValuesDTO) {
	row.AbsentEnabled, row.AbsentConsecutive = v.AbsentEnabled, v.AbsentConsecutive
	row.MissedEnabled, row.MissedConsecutive = v.MissedEnabled, v.MissedConsecutive
	row.ScoreDropEnabled, row.ScoreDropPercent, row.ScoreWindow = v.ScoreDropEnabled, v.ScoreDropPercent, v.ScoreWindow
	row.InactiveEnabled, row.InactiveDays = v.InactiveEnabled, v.InactiveDays
	row.AINeedsAttentionEnabled, row.NoParentEnabled = v.AINeedsAttentionEnabled, v.NoParentEnabled
}

// thresholdLayer: một cấp đã đọc (nil row = cấp này không ghi đè gì).
type thresholdLayer struct {
	source string
	row    *model.StudentAlertThreshold
}

// resolveAlertThresholds gộp các cấp theo thứ tự từ xa tới gần (teacher, class, student): trường khác null của cấp
// sau đè cấp trước. Hàm thuần — test thứ tự ưu tiên không cần DB.
func resolveAlertThresholds(layers ...thresholdLayer) (dto.EffectiveAlertThresholdsDTO, map[string]string) {
	eff := defaultAlertThresholds
	sources := make(map[string]string, len(thresholdFields))
	for _, f := range thresholdFields {
		sources[f.name] = thresholdSourceDefault
	}
	for _, layer := range layers {
		if layer.row == nil {
			continue
		}
		v := thresholdValuesOf(layer.row)
		for _, f := range thresholdFields {
			if f.getInt != nil {
				if x := f.getInt(&v); x != nil {
					f.setInt(&eff, *x)
					sources[f.name] = layer.source
				}
				continue
			}
			if x := f.getBool(&v); x != nil {
				f.setBool(&eff, *x)
				sources[f.name] = layer.source
			}
		}
	}
	return eff, sources
}

// ===== Đọc dòng ngưỡng =====

func (s *StudentInsightService) teacherThresholdRow(ctx context.Context, teacherID uuid.UUID) (*model.StudentAlertThreshold, error) {
	return s.findThreshold(ctx, "scope = ? AND teacher_id = ?", model.AlertThresholdScopeTeacher, teacherID)
}

func (s *StudentInsightService) orgThresholdRow(ctx context.Context, orgID uuid.UUID) (*model.StudentAlertThreshold, error) {
	return s.findThreshold(ctx, "scope = ? AND organization_id = ?", model.AlertThresholdScopeOrg, orgID)
}

func (s *StudentInsightService) classThresholdRow(ctx context.Context, classID uuid.UUID) (*model.StudentAlertThreshold, error) {
	return s.findThreshold(ctx, "scope = ? AND class_id = ?", model.AlertThresholdScopeClass, classID)
}

func (s *StudentInsightService) studentThresholdRow(ctx context.Context, classID, studentID uuid.UUID) (*model.StudentAlertThreshold, error) {
	return s.findThreshold(ctx, "scope = ? AND class_id = ? AND student_id = ?", model.AlertThresholdScopeStudent, classID, studentID)
}

func (s *StudentInsightService) findThreshold(ctx context.Context, where string, args ...interface{}) (*model.StudentAlertThreshold, error) {
	var row model.StudentAlertThreshold
	err := s.db.WithContext(ctx).Where(where, args...).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load alert thresholds: %w", err)
	}
	return &row, nil
}

// classOwnerTeacher: giảng viên có ngưỡng cấp "giảng viên" áp cho lớp — giảng viên chính, không có thì người tạo lớp.
func (s *StudentInsightService) classOwnerTeacher(ctx context.Context, classID uuid.UUID) (*uuid.UUID, error) {
	var ids []uuid.UUID
	err := s.db.WithContext(ctx).Raw(`SELECT COALESCE(
  (SELECT tc.teacher_id FROM teacher_classes tc WHERE tc.class_id = c.id AND tc.role = 'primary' ORDER BY tc.assigned_at LIMIT 1),
  c.created_by) FROM classes c WHERE c.id = ?`, classID).Scan(&ids).Error
	if err != nil {
		return nil, fmt.Errorf("load class primary teacher: %w", err)
	}
	if len(ids) == 0 || ids[0] == uuid.Nil {
		return nil, nil
	}
	return &ids[0], nil
}

// classOrganization: tổ chức sở hữu lớp (nil = lớp cá nhân).
func (s *StudentInsightService) classOrganization(ctx context.Context, classID uuid.UUID) (*uuid.UUID, error) {
	var ids []*uuid.UUID
	if err := s.db.WithContext(ctx).Raw(`SELECT organization_id FROM classes WHERE id = ?`, classID).Scan(&ids).Error; err != nil {
		return nil, fmt.Errorf("load class organization: %w", err)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return ids[0], nil
}

// classThresholdLayers: các cấp teacher + org + class của một lớp (dùng chung cho mọi học viên lớp đó), đúng thứ tự từ xa tới
// gần (cấp tổ chức đè cấp giảng viên chính); phần tử CUỐI là cấp lớp, các phần tử trước là cấp cha của nó.
func (s *StudentInsightService) classThresholdLayers(ctx context.Context, classID uuid.UUID) ([]thresholdLayer, error) {
	layers := []thresholdLayer{{source: thresholdSourceTeacher}, {source: thresholdSourceOrg}, {source: thresholdSourceClass}}
	owner, err := s.classOwnerTeacher(ctx, classID)
	if err != nil {
		return nil, err
	}
	if owner != nil {
		if layers[0].row, err = s.teacherThresholdRow(ctx, *owner); err != nil {
			return nil, err
		}
	}
	org, err := s.classOrganization(ctx, classID)
	if err != nil {
		return nil, err
	}
	if org != nil {
		if layers[1].row, err = s.orgThresholdRow(ctx, *org); err != nil {
			return nil, err
		}
	}
	if layers[2].row, err = s.classThresholdRow(ctx, classID); err != nil {
		return nil, err
	}
	return layers, nil
}

// studentThresholdRowsOfClass: mọi dòng ghi đè cấp học viên của lớp (một câu, không N+1).
func (s *StudentInsightService) studentThresholdRowsOfClass(ctx context.Context, classID uuid.UUID) (map[uuid.UUID]*model.StudentAlertThreshold, error) {
	var rows []model.StudentAlertThreshold
	if err := s.db.WithContext(ctx).Where("scope = ? AND class_id = ?", model.AlertThresholdScopeStudent, classID).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("load student alert thresholds: %w", err)
	}
	out := make(map[uuid.UUID]*model.StudentAlertThreshold, len(rows))
	for i := range rows {
		if rows[i].StudentID != nil {
			out[*rows[i].StudentID] = &rows[i]
		}
	}
	return out, nil
}

// ===== API ngưỡng =====

func thresholdResponse(scope string, row *model.StudentAlertThreshold, parents []thresholdLayer) *dto.AlertThresholdsResponseDTO {
	inherited, _ := resolveAlertThresholds(parents...)
	effective, sources := resolveAlertThresholds(append(append([]thresholdLayer(nil), parents...), thresholdLayer{source: scope, row: row})...)
	out := &dto.AlertThresholdsResponseDTO{Scope: scope, Values: thresholdValuesOf(row), Inherited: inherited,
		Effective: effective, Sources: sources, Defaults: defaultAlertThresholds}
	if row != nil {
		at := row.UpdatedAt
		out.UpdatedAt = &at
	}
	return out
}

// GetTeacherThresholds: ngưỡng mặc định riêng của người gọi (cấp giảng viên); trong phạm vi tổ chức là ngưỡng mặc định của tổ chức.
func (s *StudentInsightService) GetTeacherThresholds(ctx context.Context, actorID uuid.UUID) (*dto.AlertThresholdsResponseDTO, error) {
	if org, scoped := insightOrgScopeOf(ctx); scoped {
		return s.getOrgThresholds(ctx, actorID, org)
	}
	row, err := s.teacherThresholdRow(ctx, actorID)
	if err != nil {
		return nil, err
	}
	out := thresholdResponse(model.AlertThresholdScopeTeacher, row, nil)
	out.TeacherID = &actorID
	return out, nil
}

// PutTeacherThresholds ghi thay dòng cấp giảng viên của người gọi.
func (s *StudentInsightService) PutTeacherThresholds(ctx context.Context, actorID uuid.UUID, v dto.AlertThresholdValuesDTO) (*dto.AlertThresholdsResponseDTO, error) {
	if org, scoped := insightOrgScopeOf(ctx); scoped {
		return s.putOrgThresholds(ctx, actorID, org, v)
	}
	if err := s.ensureTeacherCapable(ctx, actorID); err != nil {
		return nil, err
	}
	if err := validateAlertThresholds(v); err != nil {
		return nil, err
	}
	row := &model.StudentAlertThreshold{Scope: model.AlertThresholdScopeTeacher, TeacherID: &actorID}
	if err := s.upsertThreshold(ctx, row, v, actorID, []string{"teacher_id"}, "scope = 'teacher'"); err != nil {
		return nil, err
	}
	return s.GetTeacherThresholds(ctx, actorID)
}

// GetClassThresholds: cấp lớp. Người quản lý lớp (đọc); người không thấy lớp 404.
func (s *StudentInsightService) GetClassThresholds(ctx context.Context, actorID, classID uuid.UUID) (*dto.AlertThresholdsResponseDTO, error) {
	if err := s.ensureReadsClass(ctx, actorID, classID); err != nil {
		return nil, err
	}
	return s.classThresholdsResponse(ctx, classID)
}

func (s *StudentInsightService) classThresholdsResponse(ctx context.Context, classID uuid.UUID) (*dto.AlertThresholdsResponseDTO, error) {
	layers, err := s.classThresholdLayers(ctx, classID)
	if err != nil {
		return nil, err
	}
	last := len(layers) - 1
	out := thresholdResponse(model.AlertThresholdScopeClass, layers[last].row, layers[:last])
	out.ClassID = &classID
	return out, nil
}

// PutClassThresholds ghi thay dòng cấp lớp (quyền ghi lớp, lớp chưa lưu trữ).
func (s *StudentInsightService) PutClassThresholds(ctx context.Context, actorID, classID uuid.UUID, v dto.AlertThresholdValuesDTO) (*dto.AlertThresholdsResponseDTO, error) {
	if err := s.ensureCanWriteClass(ctx, actorID, classID); err != nil {
		return nil, err
	}
	if err := validateAlertThresholds(v); err != nil {
		return nil, err
	}
	row := &model.StudentAlertThreshold{Scope: model.AlertThresholdScopeClass, ClassID: &classID}
	if err := s.upsertThreshold(ctx, row, v, actorID, []string{"class_id"}, "scope = 'class'"); err != nil {
		return nil, err
	}
	return s.classThresholdsResponse(ctx, classID)
}

// DeleteClassThresholds bỏ mọi ghi đè cấp lớp (về kế thừa giảng viên/mặc định).
func (s *StudentInsightService) DeleteClassThresholds(ctx context.Context, actorID, classID uuid.UUID) (*dto.AlertThresholdsResponseDTO, error) {
	if err := s.ensureCanWriteClass(ctx, actorID, classID); err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).Where("scope = ? AND class_id = ?", model.AlertThresholdScopeClass, classID).
		Delete(&model.StudentAlertThreshold{}).Error; err != nil {
		return nil, fmt.Errorf("delete class thresholds: %w", err)
	}
	return s.classThresholdsResponse(ctx, classID)
}

// GetStudentThresholds: cấp học viên trong một lớp. Học viên phải đang học lớp người gọi quản lý; không thì 404.
func (s *StudentInsightService) GetStudentThresholds(ctx context.Context, actorID, classID, studentID uuid.UUID) (*dto.AlertThresholdsResponseDTO, error) {
	if err := s.ensureReadsClass(ctx, actorID, classID); err != nil {
		return nil, err
	}
	if err := s.ensureStudentInClass(ctx, classID, studentID); err != nil {
		return nil, err
	}
	return s.studentThresholdsResponse(ctx, classID, studentID)
}

func (s *StudentInsightService) studentThresholdsResponse(ctx context.Context, classID, studentID uuid.UUID) (*dto.AlertThresholdsResponseDTO, error) {
	layers, err := s.classThresholdLayers(ctx, classID)
	if err != nil {
		return nil, err
	}
	row, err := s.studentThresholdRow(ctx, classID, studentID)
	if err != nil {
		return nil, err
	}
	out := thresholdResponse(model.AlertThresholdScopeStudent, row, layers)
	out.ClassID, out.StudentID = &classID, &studentID
	return out, nil
}

func (s *StudentInsightService) PutStudentThresholds(ctx context.Context, actorID, classID, studentID uuid.UUID, v dto.AlertThresholdValuesDTO) (*dto.AlertThresholdsResponseDTO, error) {
	if err := s.ensureCanWriteClass(ctx, actorID, classID); err != nil {
		return nil, err
	}
	if err := s.ensureStudentInClass(ctx, classID, studentID); err != nil {
		return nil, err
	}
	if err := validateAlertThresholds(v); err != nil {
		return nil, err
	}
	row := &model.StudentAlertThreshold{Scope: model.AlertThresholdScopeStudent, ClassID: &classID, StudentID: &studentID}
	if err := s.upsertThreshold(ctx, row, v, actorID, []string{"class_id", "student_id"}, "scope = 'student'"); err != nil {
		return nil, err
	}
	return s.studentThresholdsResponse(ctx, classID, studentID)
}

func (s *StudentInsightService) DeleteStudentThresholds(ctx context.Context, actorID, classID, studentID uuid.UUID) (*dto.AlertThresholdsResponseDTO, error) {
	if err := s.ensureCanWriteClass(ctx, actorID, classID); err != nil {
		return nil, err
	}
	if err := s.ensureStudentInClass(ctx, classID, studentID); err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).Where("scope = ? AND class_id = ? AND student_id = ?", model.AlertThresholdScopeStudent, classID, studentID).
		Delete(&model.StudentAlertThreshold{}).Error; err != nil {
		return nil, fmt.Errorf("delete student thresholds: %w", err)
	}
	return s.studentThresholdsResponse(ctx, classID, studentID)
}

// upsertThreshold ghi thay một dòng ngưỡng theo unique partial index của cấp đó (INSERT ... ON CONFLICT DO UPDATE): hai
// lần lưu đồng thời không tạo hai dòng.
func (s *StudentInsightService) upsertThreshold(ctx context.Context, row *model.StudentAlertThreshold, v dto.AlertThresholdValuesDTO,
	actorID uuid.UUID, conflictCols []string, conflictWhere string) error {
	applyThresholdValues(row, v)
	row.UpdatedBy = actorID
	cols := []clause.Column{}
	for _, c := range conflictCols {
		cols = append(cols, clause.Column{Name: c})
	}
	err := s.db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns:     cols,
		TargetWhere: clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: conflictWhere}}},
		DoUpdates: clause.AssignmentColumns([]string{"absent_enabled", "absent_consecutive", "missed_enabled", "missed_consecutive",
			"score_drop_enabled", "score_drop_percent", "score_window", "inactive_enabled", "inactive_days",
			"ai_needs_attention_enabled", "no_parent_enabled", "updated_by", "updated_at"}),
	}).Create(row).Error
	if err != nil {
		return fmt.Errorf("save alert thresholds: %w", err)
	}
	return nil
}

// errInsightStudentNotFound: 404 dùng chung cho lớp/học viên/cảnh báo người gọi không thấy (không phân biệt "không tồn tại" và
// "không có quyền" để không dò được id).
var errInsightStudentNotFound = &apperr.KnownError{Status: http.StatusNotFound, Code: apperr.NotFoundCode,
	Message: "Không tìm thấy học viên trong các lớp bạn quản lý."}
