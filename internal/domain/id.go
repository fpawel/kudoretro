package domain

import "uuid"

// ID представляет случайный идентификатор сущности.
type ID string

// NewID использует UUIDv4, чтобы метка времени UUIDv7 не выдавала порядок создания.
func NewID() ID {
	return ID(uuid.New().String())
}
