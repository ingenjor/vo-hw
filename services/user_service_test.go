package services

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"go-microservice/models"
)

func TestCRUDFlow(t *testing.T) {
	s := NewUserService()

	created, err := s.Create(models.User{Name: "  Test User  ", Email: "Test@Example.COM"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ID != 1 {
		t.Fatalf("ожидался ID=1, получен %d", created.ID)
	}
	if created.Email != "test@example.com" || created.Name != "Test User" {
		t.Fatalf("нормализация не сработала: %+v", created)
	}

	got, err := s.Get(created.ID)
	if err != nil || got.Email != created.Email {
		t.Fatalf("Get: %v %+v", err, got)
	}

	updated, err := s.Update(created.ID, models.User{Name: "New Name", Email: "new@example.com"})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.ID != created.ID || updated.Name != "New Name" {
		t.Fatalf("Update вернул неверные данные: %+v", updated)
	}

	if err := s.Delete(created.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := s.Get(created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("после Delete ожидался ErrNotFound, получен %v", err)
	}
	if err := s.Delete(created.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("повторный Delete должен давать ErrNotFound, получен %v", err)
	}
}

func TestValidation(t *testing.T) {
	s := NewUserService()
	cases := []models.User{
		{Name: "", Email: "a@b.com"},
		{Name: "X", Email: "a@b.com"},
		{Name: "Valid Name", Email: "not-an-email"},
		{Name: "Valid Name", Email: "a@b"},
		{Name: "Valid Name", Email: ""},
	}
	for i, u := range cases {
		if _, err := s.Create(u); err == nil {
			t.Errorf("кейс %d: ожидалась ошибка валидации для %+v", i, u)
		} else {
			var ve *models.ValidationError
			if !errors.As(err, &ve) {
				t.Errorf("кейс %d: ожидался ValidationError, получен %T", i, err)
			}
		}
	}
}

func TestEmailUniqueness(t *testing.T) {
	s := NewUserService()
	if _, err := s.Create(models.User{Name: "First", Email: "dup@example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(models.User{Name: "Second", Email: "DUP@example.com"}); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("ожидался ErrEmailTaken, получен %v", err)
	}
	second, err := s.Create(models.User{Name: "Second", Email: "second@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(second.ID, models.User{Name: "Second", Email: "dup@example.com"}); !errors.Is(err, ErrEmailTaken) {
		t.Fatalf("Update на чужой email должен давать ErrEmailTaken, получен %v", err)
	}
	if _, err := s.Update(second.ID, models.User{Name: "Second", Email: "second@example.com"}); err != nil {
		t.Fatalf("Update с собственным email должен проходить: %v", err)
	}
}

// TestConcurrentCreate — 200 параллельных Create: без гонок (go test -race),
// без дублей ID и без ID=0.
func TestConcurrentCreate(t *testing.T) {
	s := NewUserService()
	const n = 200
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			u := models.User{Name: fmt.Sprintf("User %d", i), Email: fmt.Sprintf("user%d@example.com", i)}
			if _, err := s.Create(u); err != nil {
				t.Errorf("Create %d: %v", i, err)
			}
		}(i)
	}
	wg.Wait()

	if s.Count() != n {
		t.Fatalf("ожидалось %d пользователей, получено %d", n, s.Count())
	}
	seen := make(map[int]bool, n)
	for _, u := range s.List() {
		if u.ID == 0 {
			t.Fatal("найден пользователь с ID=0")
		}
		if seen[u.ID] {
			t.Fatalf("дубликат ID=%d", u.ID)
		}
		seen[u.ID] = true
	}
}

// TestConcurrentReadWrite — читатели и писатели одновременно (проверка -race).
func TestConcurrentReadWrite(t *testing.T) {
	s := NewUserService()
	base, _ := s.Create(models.User{Name: "Base", Email: "base@example.com"})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_ = s.List()
				_, _ = s.Get(base.ID)
			}
		}()
	}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_, _ = s.Update(base.ID, models.User{Name: fmt.Sprintf("W%d-%d", i, j), Email: "base@example.com"})
			}
		}(i)
	}
	wg.Wait()
}
