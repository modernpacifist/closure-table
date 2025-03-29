package main

import (
	"database/sql"
	"time"

	"github.com/google/uuid"
)

type Data struct {
	Name      string
	Status    int
	Value     float64
	Active    bool
	Address   string
	CreatedAt time.Time
}

type Node[T any] struct {
	ID       uuid.UUID
	ParentID sql.NullInt64
	Data     T
}

func main() {

}
