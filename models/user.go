// Package models содержит доменные модели и валидацию входных данных.
package models

import (
	"fmt"
	"regexp"
	"strings"
)

// User — пользовательская сущность, которой управляет REST API.
type User struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
}

// ValidationError — ошибка валидации поля (маппится в HTTP 400).
// Добавлено относительно примера из ТЗ, где валидации не было.
type ValidationError struct {
	Field   string
	Message string
}

func (e *ValidationError) Error() string {
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

// emailRe — прагматичная проверка формата email (не полная RFC 5322,
// достаточная для прикладного API).
var emailRe = regexp.MustCompile(`^[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}$`)

// Normalize приводит поля к каноническому виду: обрезает пробелы,
// email приводит к нижнему регистру (уникальность проверяется без учёта регистра).
func (u *User) Normalize() {
	u.Name = strings.TrimSpace(u.Name)
	u.Email = strings.ToLower(strings.TrimSpace(u.Email))
}

// Validate проверяет бизнес-правила перед записью в хранилище.
func (u *User) Validate() error {
	if l := len([]rune(u.Name)); l < 2 || l > 100 {
		return &ValidationError{Field: "name", Message: "обязательное поле, от 2 до 100 символов"}
	}
	if len(u.Email) > 254 || !emailRe.MatchString(u.Email) {
		return &ValidationError{Field: "email", Message: "некорректный формат email"}
	}
	return nil
}
