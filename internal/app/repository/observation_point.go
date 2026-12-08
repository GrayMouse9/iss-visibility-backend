package repository

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"iss-visibility/internal/app/ds"
)

// Число лайков в таблице услуг не хранится — оно считается запросом.
// Liked — признак 0/1: отметка текущего пользователя.
type ObservationPointWithLikes struct {
	ds.ObservationPoint
	Likes int
	Liked int
}

// LEFT JOIN оставляет в выборке и услуги, которые никто не отметил.
func observationPointsWithLikes(db *gorm.DB, userID uint) *gorm.DB {
	return db.Model(&ds.ObservationPoint{}).
		Select(`observation_points.*,
		        COUNT(observation_point_likes.id) AS likes,
		        COALESCE(MAX(CASE WHEN observation_point_likes.user_id = ? THEN 1 ELSE 0 END), 0) AS liked`,
			userID).
		Joins("LEFT JOIN observation_point_likes ON observation_point_likes.observation_point_id = observation_points.id").
		Group("observation_points.id")
}

// Scan, в отличие от First, не считает пустой результат ошибкой.
func one(query *gorm.DB) (ObservationPointWithLikes, error) {
	var point ObservationPointWithLikes

	if err := query.Limit(1).Scan(&point).Error; err != nil {
		return point, err
	}
	if point.ID == 0 {
		return point, ErrNotFound
	}

	return point, nil
}

// Фильтрация по широте выполняется базой, а не приложением.
func (r *Repository) PublishedObservationPoints(userID uint, minLatitude float64, limit, offset *int) ([]ObservationPointWithLikes, int64, error) {
	var points []ObservationPointWithLikes
	var total int64

	filter := func(db *gorm.DB) *gorm.DB {
		return db.Where("observation_points.status = ? AND observation_points.latitude >= ?", ds.StatusPublished, minLatitude)
	}
	catalog := func(db *gorm.DB) *gorm.DB {
		return observationPointsWithLikes(db, userID).Scopes(filter).Order("observation_points.id")
	}
	if limit == nil && offset == nil {
		err := catalog(r.db).Scan(&points).Error
		return points, total, err
	}

	// Подсчёт и страница видят одно и то же состояние каталога.
	err := r.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&ds.ObservationPoint{}).Scopes(filter).Count(&total).Error; err != nil {
			return err
		}

		query := catalog(tx)
		if limit != nil {
			query = query.Limit(*limit)
		}
		if offset != nil {
			query = query.Offset(*offset)
		}
		return query.Scan(&points).Error
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	return points, total, err
}

func (r *Repository) RandomPublishedObservationPointIDs(ctx context.Context, previous []uint) ([]uint, error) {
	const feedSize = 100
	var ids []uint

	published := r.db.WithContext(ctx).Model(&ds.ObservationPoint{}).
		Where("status = ?", ds.StatusPublished).
		Order("RANDOM()")
	query := published.Session(&gorm.Session{})
	if len(previous) > 0 {
		query = query.Where("id NOT IN ?", previous)
	}
	if err := query.Limit(feedSize).Pluck("id", &ids).Error; err != nil {
		return nil, err
	}

	// В маленьком каталоге дополняем набор точками из предыдущей сотни.
	if len(ids) < feedSize && len(previous) > 0 {
		var remaining []uint
		if err := published.Where("id IN ?", previous).
			Limit(feedSize-len(ids)).Pluck("id", &remaining).Error; err != nil {
			return nil, err
		}
		ids = append(ids, remaining...)
	}
	return ids, nil
}

func (r *Repository) PublishedObservationPointByID(userID, id uint) (ObservationPointWithLikes, error) {
	// Единственный метод, написанный на чистом SQL: остальные собраны средствами GORM.
	query := `SELECT observation_points.id, name, COALESCE(description, ''), status,
	                 COALESCE(image_url, ''), COALESCE(video_url, ''),
	                 latitude, longitude, date_created, date_formed, creator_id,
	                 COUNT(observation_point_likes.id) AS likes,
	                 COALESCE(MAX(CASE WHEN observation_point_likes.user_id = $1
	                                   THEN 1 ELSE 0 END), 0) AS liked
	          FROM observation_points
	          LEFT JOIN observation_point_likes ON observation_point_likes.observation_point_id = observation_points.id
	          WHERE observation_points.id = $2 AND status = $3
	          GROUP BY observation_points.id`

	row := r.db.Raw(query, userID, id, ds.StatusPublished).Row()

	point := ObservationPointWithLikes{}
	var (
		latitude   sql.NullFloat64
		longitude  sql.NullFloat64
		dateFormed sql.NullTime
	)

	err := row.Scan(
		&point.ID,
		&point.Name,
		&point.Description,
		&point.Status,
		&point.ImageURL,
		&point.VideoURL,
		&latitude,
		&longitude,
		&point.DateCreated,
		&dateFormed,
		&point.CreatorID,
		&point.Likes,
		&point.Liked,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ObservationPointWithLikes{}, ErrNotFound
		}
		return ObservationPointWithLikes{}, err
	}

	if latitude.Valid {
		point.Latitude = &latitude.Float64
	}
	if longitude.Valid {
		point.Longitude = &longitude.Float64
	}
	if dateFormed.Valid {
		point.DateFormed = &dateFormed.Time
	}

	return point, nil
}

// Черновик у пользователя один — это держит индекс idx_one_draft_per_creator.
func (r *Repository) DraftObservationPoint(userID uint) (ObservationPointWithLikes, error) {
	return one(observationPointsWithLikes(r.db, userID).
		Where("status = ? AND creator_id = ?", ds.StatusDraft, userID))
}

// Создатель берётся из токена, с клиента он не принимается.
// Координаты и ссылки на файлы здесь не заполняются.
func (r *Repository) CreateObservationPointDraft(userID uint, name string) (ds.ObservationPoint, error) {
	// Индекс idx_one_draft_per_creator не даст создать второй черновик,
	// но понятную ошибку вместо нарушения ограничения вернуть лучше самим.
	_, err := r.DraftObservationPoint(userID)
	switch {
	case err == nil:
		return ds.ObservationPoint{}, ErrDraftExists
	case !errors.Is(err, ErrNotFound):
		return ds.ObservationPoint{}, err
	}

	point := ds.ObservationPoint{
		Name:        name,
		Status:      ds.StatusDraft,
		DateCreated: time.Now(),
		CreatorID:   userID,
	}

	err = r.db.Omit("Creator").Create(&point).Error

	return point, err
}

// Публикация возможна только из черновика и только своего: вернуть назад в черновик нельзя.
func (r *Repository) PublishObservationPoint(id, userID uint, description string, latitude, longitude float64) error {
	result := r.db.Model(&ds.ObservationPoint{}).
		Where("id = ? AND creator_id = ? AND status = ?", id, userID, ds.StatusDraft).
		Updates(map[string]any{
			"description": description,
			"latitude":    latitude,
			"longitude":   longitude,
			"status":      ds.StatusPublished,
			"date_formed": time.Now(),
		})

	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrNotFound
	}

	return nil
}

// Логическое удаление: по заданию SQL-запросом без ORM, строка остаётся.
// Удалить можно только свою услугу.
func (r *Repository) DeleteObservationPoint(id, userID uint) error {
	result := r.db.Exec(
		"UPDATE observation_points SET status = ? WHERE id = ? AND creator_id = ? AND status <> ?",
		ds.StatusDeleted, id, userID, ds.StatusDeleted,
	)

	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrNotFound
	}

	return nil
}

// Отметка «нравится» ставится и снимается одним методом: 1 — поставить, 0 — снять.
func (r *Repository) SetObservationPointLike(userID, pointID uint, value int) error {
	var status string

	err := r.db.Model(&ds.ObservationPoint{}).
		Select("status").
		Where("id = ?", pointID).
		Row().Scan(&status)

	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ErrNotFound
	case err != nil:
		return err
	case status != ds.StatusPublished:
		return ErrNotFound // черновики и удалённые услуги на клиент не передаются
	}

	if value == 0 {
		return r.db.
			Where("user_id = ? AND observation_point_id = ?", userID, pointID).
			Delete(&ds.ObservationPointLike{}).Error
	}

	like := ds.ObservationPointLike{UserID: userID, ObservationPointID: pointID}

	// Уникальный индекс не даёт поставить вторую отметку: повторный запрос ничего не меняет.
	return r.db.Omit("User", "ObservationPoint").
		Clauses(clause.OnConflict{DoNothing: true}).
		Create(&like).Error
}
