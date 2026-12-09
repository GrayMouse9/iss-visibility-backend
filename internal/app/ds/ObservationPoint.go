package ds

import "time"

const (
	StatusDraft     = "черновик"
	StatusPublished = "опубликован"
	StatusDeleted   = "удален"
)

type ObservationPoint struct {
	ID            uint   `gorm:"primaryKey"`
	Name          string `gorm:"type:varchar(100);not null"`
	Description   string `gorm:"type:varchar(500)"`
	DescriptionEN string `gorm:"column:description_en;type:varchar(100);not null;default:''"`
	Status        string `gorm:"type:varchar(20);not null"`

	ImageURL string `gorm:"type:varchar(200)"`
	VideoURL string `gorm:"type:varchar(200)"`

	Latitude  *float64
	Longitude *float64

	DateCreated time.Time `gorm:"not null"`
	DateFormed  *time.Time

	CreatorID uint `gorm:"not null"`
	Creator   User `gorm:"foreignKey:CreatorID"`
}
