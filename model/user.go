package model

import "time"

type User struct {
	ID          string
	Email       string
	Name        string
	Picture     *string
	LastLoginAt *time.Time
	DisabledAt  *time.Time
	CreatedAt   time.Time
}
