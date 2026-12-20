// Package services содержит бизнес-логику: потокобезопасное хранилище
// пользователей и интеграцию с S3-совместимым хранилищем (MinIO).
package services

import (
	"errors"
	"sort"
	"sync"
	"sync/atomic"

	"go-microservice/models"
)

// Сентинел-ошибки уровня сервиса: обработчики маппят их в HTTP-коды.
var (
	ErrNotFound   = errors.New("пользователь не найден")
	ErrEmailTaken = errors.New("email уже занят другим пользователем")
)

// UserService — in-memory хранилище.
//
// Конкурентность: sync.RWMutex позволяет множеству читателей (GET под нагрузкой)
// работать параллельно, писатели берут эксклюзивную блокировку на короткое время.
// ID генерируется атомарным счётчиком — без гонок и без ID=0.
type UserService struct {
	mu     sync.RWMutex
	users  map[int]models.User
	emails map[string]int // индекс уникальности email -> userID
	nextID atomic.Int64
}

func NewUserService() *UserService {
	return &UserService{
		users:  make(map[int]models.User),
		emails: make(map[string]int),
	}
}

// List возвращает копию списка всех пользователей, отсортированную по ID
// (стабильный порядок важен для клиентов и тестов).
func (s *UserService) List() []models.User {
	s.mu.RLock()
	out := make([]models.User, 0, len(s.users))
	for _, u := range s.users {
		out = append(out, u)
	}
	s.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Get возвращает пользователя по ID или ErrNotFound.
func (s *UserService) Get(id int) (models.User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	u, ok := s.users[id]
	if !ok {
		return models.User{}, ErrNotFound
	}
	return u, nil
}

// Create валидирует данные, проверяет уникальность email и присваивает ID.
// Возвращает сохранённую сущность — логирование делается ПОСЛЕ присвоения ID.
func (s *UserService) Create(u models.User) (models.User, error) {
	u.Normalize()
	if err := u.Validate(); err != nil {
		return models.User{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.emails[u.Email]; ok {
		return models.User{}, ErrEmailTaken
	}
	u.ID = int(s.nextID.Add(1))
	s.users[u.ID] = u
	s.emails[u.Email] = u.ID
	return u, nil
}

// Update полностью заменяет данные пользователя (PUT-семантика).
func (s *UserService) Update(id int, u models.User) (models.User, error) {
	u.Normalize()
	if err := u.Validate(); err != nil {
		return models.User{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.users[id]
	if !ok {
		return models.User{}, ErrNotFound
	}
	if owner, ok := s.emails[u.Email]; ok && owner != id {
		return models.User{}, ErrEmailTaken
	}
	delete(s.emails, old.Email)
	u.ID = id
	s.users[id] = u
	s.emails[u.Email] = id
	return u, nil
}

// Delete удаляет пользователя или возвращает ErrNotFound.
func (s *UserService) Delete(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.users[id]
	if !ok {
		return ErrNotFound
	}
	delete(s.emails, old.Email)
	delete(s.users, id)
	return nil
}

// Count — количество пользователей (для метрик/health).
func (s *UserService) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.users)
}
