package notification

import (
	"context"
	"errors"
	"time"

	"github.com/0xMinomus/coora-backend/internal/webpush"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Repository interface {
	CreateIdempotent(ctx context.Context, in CreateInput) (bool, error)
	ListForUser(ctx context.Context, userID, workspaceID string, unreadOnly bool, limit int) ([]Notification, int64, error)
	MarkRead(ctx context.Context, userID, notificationID string) (Notification, error)
	MarkAllRead(ctx context.Context, userID, workspaceID string) (int64, error)

	ListDueTasks(ctx context.Context, workspaceID string, cutoff time.Time) ([]DueTask, error)
	ListDueReminders(ctx context.Context, workspaceID string, now time.Time) ([]DueReminder, error)
	MarkReminderSent(ctx context.Context, reminderID string) error
	CancelTaskReminders(ctx context.Context, workspaceID, taskID string) error

	UpsertPushSubscription(ctx context.Context, userID, endpoint, p256dh, authSecret, userAgent string) error
	DeletePushSubscription(ctx context.Context, userID, endpoint string) error
	ListUserPushSubscriptions(ctx context.Context, userID string) ([]webpush.Subscription, error)
	ListWorkspaceOtherMemberIDs(ctx context.Context, workspaceID, excludeUserID string) ([]string, error)
	EnsureVAPIDKeys(ctx context.Context, configuredPub, configuredPriv string) (webpush.KeyPair, error)
}

type notificationRow struct {
	ID          string     `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	WorkspaceID string     `gorm:"column:workspace_id"`
	UserID      string     `gorm:"column:user_id"`
	TaskID      *string    `gorm:"column:task_id"`
	ScheduleID  *string    `gorm:"column:schedule_id"`
	Kind        string     `gorm:"column:kind"`
	Title       string     `gorm:"column:title"`
	Body        string     `gorm:"column:body"`
	DedupKey    string     `gorm:"column:dedup_key"`
	IsRead      bool       `gorm:"column:is_read"`
	ReadAt      *time.Time `gorm:"column:read_at"`
	CreatedAt   time.Time  `gorm:"column:created_at"`
}

func (notificationRow) TableName() string { return "notifications" }

func (r notificationRow) toDomain() Notification {
	return Notification{
		ID:          r.ID,
		WorkspaceID: r.WorkspaceID,
		UserID:      r.UserID,
		TaskID:      r.TaskID,
		ScheduleID:  r.ScheduleID,
		Kind:        r.Kind,
		Title:       r.Title,
		Body:        r.Body,
		DedupKey:    r.DedupKey,
		IsRead:      r.IsRead,
		ReadAt:      r.ReadAt,
		CreatedAt:   r.CreatedAt,
	}
}

type GormRepository struct {
	db *gorm.DB
}

func NewGormRepository(db *gorm.DB) *GormRepository {
	return &GormRepository{db: db}
}

func (r *GormRepository) CreateIdempotent(ctx context.Context, in CreateInput) (bool, error) {
	row := notificationRow{
		WorkspaceID: in.WorkspaceID,
		UserID:      in.UserID,
		TaskID:      in.TaskID,
		ScheduleID:  in.ScheduleID,
		Kind:        in.Kind,
		Title:       in.Title,
		Body:        in.Body,
		DedupKey:    in.DedupKey,
	}
	res := r.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}, {Name: "dedup_key"}},
			DoNothing: true,
		}).
		Create(&row)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

func (r *GormRepository) ListForUser(ctx context.Context, userID, workspaceID string, unreadOnly bool, limit int) ([]Notification, int64, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	q := r.db.WithContext(ctx).Model(&notificationRow{}).Where("user_id = ?", userID)
	countQ := r.db.WithContext(ctx).Model(&notificationRow{}).Where("user_id = ? AND is_read = FALSE", userID)
	if workspaceID != "" {
		q = q.Where("workspace_id = ?", workspaceID)
		countQ = countQ.Where("workspace_id = ?", workspaceID)
	}
	if unreadOnly {
		q = q.Where("is_read = FALSE")
	}

	var unreadCount int64
	if err := countQ.Count(&unreadCount).Error; err != nil {
		return nil, 0, err
	}

	var rows []notificationRow
	if err := q.Order("created_at DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	out := make([]Notification, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.toDomain())
	}
	return out, unreadCount, nil
}

func (r *GormRepository) MarkRead(ctx context.Context, userID, notificationID string) (Notification, error) {
	res := r.db.WithContext(ctx).Model(&notificationRow{}).
		Where("id = ? AND user_id = ?", notificationID, userID).
		Updates(map[string]any{
			"is_read": true,
			"read_at": gorm.Expr("COALESCE(read_at, NOW())"),
		})
	if res.Error != nil {
		return Notification{}, res.Error
	}
	if res.RowsAffected == 0 {
		return Notification{}, ErrNotFound
	}
	var row notificationRow
	if err := r.db.WithContext(ctx).Where("id = ? AND user_id = ?", notificationID, userID).First(&row).Error; err != nil {
		return Notification{}, err
	}
	return row.toDomain(), nil
}

func (r *GormRepository) MarkAllRead(ctx context.Context, userID, workspaceID string) (int64, error) {
	q := r.db.WithContext(ctx).Model(&notificationRow{}).Where("user_id = ? AND is_read = FALSE", userID)
	if workspaceID != "" {
		q = q.Where("workspace_id = ?", workspaceID)
	}
	res := q.Updates(map[string]any{
		"is_read": true,
		"read_at": gorm.Expr("NOW()"),
	})
	return res.RowsAffected, res.Error
}

func (r *GormRepository) ListDueTasks(ctx context.Context, workspaceID string, cutoff time.Time) ([]DueTask, error) {
	q := r.db.WithContext(ctx).
		Table("tasks").
		Select("id, workspace_id, title, status, assignee_id, created_by, due_at").
		Where("due_at IS NOT NULL AND due_at <= ? AND status <> 'completed'", cutoff.UTC())
	if workspaceID != "" {
		q = q.Where("workspace_id = ?", workspaceID)
	}
	var out []DueTask
	err := q.Order("due_at ASC").Limit(200).Scan(&out).Error
	return out, err
}

func (r *GormRepository) ListDueReminders(ctx context.Context, workspaceID string, now time.Time) ([]DueReminder, error) {
	q := r.db.WithContext(ctx).
		Table("reminders AS r").
		Select(`
			r.id, r.workspace_id, r.target_type, r.target_id, r.remind_at,
			COALESCE(t.title, s.title, 'Reminder') AS title,
			COALESCE(t.assignee_id, t.created_by, s.created_by) AS owner_user_id,
			COALESCE(t.status, '') AS task_status
		`).
		Joins("LEFT JOIN tasks t ON r.target_type = 'task' AND t.id = r.target_id AND t.workspace_id = r.workspace_id").
		Joins("LEFT JOIN schedules s ON r.target_type = 'schedule' AND s.id = r.target_id AND s.workspace_id = r.workspace_id").
		Where("r.delivery_status = 'pending' AND r.remind_at <= ?", now.UTC())
	if workspaceID != "" {
		q = q.Where("r.workspace_id = ?", workspaceID)
	}
	var out []DueReminder
	err := q.Order("r.remind_at ASC").Limit(200).Scan(&out).Error
	return out, err
}

func (r *GormRepository) MarkReminderSent(ctx context.Context, reminderID string) error {
	return r.db.WithContext(ctx).
		Table("reminders").
		Where("id = ?", reminderID).
		Updates(map[string]any{
			"delivery_status": "sent",
			"sent_at":         gorm.Expr("COALESCE(sent_at, NOW())"),
		}).Error
}

func (r *GormRepository) CancelTaskReminders(ctx context.Context, workspaceID, taskID string) error {
	q := r.db.WithContext(ctx).
		Table("reminders").
		Where("target_type = 'task' AND target_id = ? AND delivery_status = 'pending'", taskID)
	if workspaceID != "" {
		q = q.Where("workspace_id = ?", workspaceID)
	}
	err := q.Update("delivery_status", "cancelled").Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	return err
}

type pushSubRow struct {
	ID         string    `gorm:"column:id;type:uuid;default:gen_random_uuid();primaryKey"`
	UserID     string    `gorm:"column:user_id"`
	Endpoint   string    `gorm:"column:endpoint"`
	P256DH     string    `gorm:"column:p256dh"`
	AuthSecret string    `gorm:"column:auth_secret"`
	UserAgent  string    `gorm:"column:user_agent"`
	CreatedAt  time.Time `gorm:"column:created_at"`
	UpdatedAt  time.Time `gorm:"column:updated_at"`
}

func (pushSubRow) TableName() string { return "push_subscriptions" }

func (r *GormRepository) UpsertPushSubscription(ctx context.Context, userID, endpoint, p256dh, authSecret, userAgent string) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing pushSubRow
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("endpoint = ?", endpoint).
			Take(&existing).Error
		if err == nil {
			if existing.UserID != userID {
				return ErrPushEndpointConflict
			}
			return tx.Model(&pushSubRow{}).
				Where("id = ? AND user_id = ?", existing.ID, userID).
				Updates(map[string]any{
					"p256dh":      p256dh,
					"auth_secret": authSecret,
					"user_agent":  userAgent,
					"updated_at":  gorm.Expr("NOW()"),
				}).Error
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		var count int64
		if err := tx.Model(&pushSubRow{}).Where("user_id = ?", userID).Count(&count).Error; err != nil {
			return err
		}
		if count >= MaxPushSubscriptionsPerUser {
			return ErrPushQuotaExceeded
		}

		row := pushSubRow{
			UserID:     userID,
			Endpoint:   endpoint,
			P256DH:     p256dh,
			AuthSecret: authSecret,
			UserAgent:  userAgent,
		}
		return tx.Create(&row).Error
	})
}

func (r *GormRepository) DeletePushSubscription(ctx context.Context, userID, endpoint string) error {
	q := r.db.WithContext(ctx).Where("user_id = ?", userID)
	if endpoint != "" {
		q = q.Where("endpoint = ?", endpoint)
	}
	return q.Delete(&pushSubRow{}).Error
}

func (r *GormRepository) ListUserPushSubscriptions(ctx context.Context, userID string) ([]webpush.Subscription, error) {
	var rows []pushSubRow
	if err := r.db.WithContext(ctx).
		Select("endpoint, p256dh, auth_secret").
		Where("user_id = ?", userID).
		Limit(20).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]webpush.Subscription, 0, len(rows))
	for _, row := range rows {
		out = append(out, webpush.Subscription{
			Endpoint:   row.Endpoint,
			P256DH:     row.P256DH,
			AuthSecret: row.AuthSecret,
		})
	}
	return out, nil
}

func (r *GormRepository) ListWorkspaceOtherMemberIDs(ctx context.Context, workspaceID, excludeUserID string) ([]string, error) {
	var ids []string
	err := r.db.WithContext(ctx).
		Table("workspace_members").
		Where("workspace_id = ? AND user_id <> ?", workspaceID, excludeUserID).
		Limit(100).
		Pluck("user_id", &ids).Error
	return ids, err
}

func (r *GormRepository) EnsureVAPIDKeys(ctx context.Context, configuredPub, configuredPriv string) (webpush.KeyPair, error) {
	if configuredPub != "" && configuredPriv != "" {
		return webpush.KeyPair{PublicKey: configuredPub, PrivateKey: configuredPriv}, nil
	}
	gen, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		return webpush.KeyPair{}, err
	}
	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(
			`INSERT INTO app_settings (key, value) VALUES ('vapid_public_key', ?) ON CONFLICT (key) DO NOTHING`,
			gen.PublicKey,
		).Error; err != nil {
			return err
		}
		if err := tx.Exec(
			`INSERT INTO app_settings (key, value) VALUES ('vapid_private_key', ?) ON CONFLICT (key) DO NOTHING`,
			gen.PrivateKey,
		).Error; err != nil {
			return err
		}
		var rows []struct {
			Key   string `gorm:"column:key"`
			Value string `gorm:"column:value"`
		}
		if err := tx.Raw(`SELECT key, value FROM app_settings WHERE key IN ('vapid_public_key', 'vapid_private_key')`).Scan(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			switch row.Key {
			case "vapid_public_key":
				gen.PublicKey = row.Value
			case "vapid_private_key":
				gen.PrivateKey = row.Value
			}
		}
		return nil
	})
	return gen, err
}
