package main

import (
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"time"

	"github.com/go-faker/faker/v4"
	"github.com/joho/godotenv"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"

	"iss-visibility/internal/app/ds"
	"iss-visibility/internal/app/dsn"
)

func main() {
	const (
		database = "iss_visibility_indexes"
		total    = 120_000
		prefix   = "Тестовая точка для индексов "
	)

	if os.Getenv("DB_NAME") != database {
		log.Fatal("Укажи DB_NAME=iss_visibility_indexes при запуске")
	}

	_ = godotenv.Load()

	db, err := gorm.Open(postgres.Open(dsn.FromEnv()), &gorm.Config{})
	if err != nil {
		log.Fatal(err)
	}

	var creator ds.User
	if err := db.Where("login = ?", "vega").First(&creator).Error; err != nil {
		log.Fatalf("Не удалось найти пользователя vega: %v", err)
	}

	var existing int64
	if err := db.Model(&ds.ObservationPoint{}).
		Where("name LIKE ?", prefix+"%").
		Count(&existing).Error; err != nil {
		log.Fatal(err)
	}
	if existing > 0 {
		log.Fatalf("В базе уже есть %d тестовых точек", existing)
	}

	points := make([]ds.ObservationPoint, 0, total)
	now := time.Now()

	for i := 1; i <= total; i++ {
		latitude := rand.Float64()*180 - 90
		longitude := rand.Float64()*360 - 180

		points = append(points, ds.ObservationPoint{
			Name:        fmt.Sprintf("%s%06d — %s", prefix, i, faker.Name()),
			Description: "Демонстрационная точка наблюдения МКС",
			Status:      ds.StatusPublished,
			Latitude:    &latitude,
			Longitude:   &longitude,
			DateCreated: now,
			DateFormed:  &now,
			CreatorID:   creator.ID,
		})
	}

	if err := db.CreateInBatches(&points, 500).Error; err != nil {
		log.Fatal(err)
	}

	log.Printf("Добавлено точек: %d", len(points))
}
