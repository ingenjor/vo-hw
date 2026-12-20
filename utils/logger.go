// Package utils содержит асинхронные компоненты (аудит, уведомления, ошибки)
// и rate limiter.
package utils

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"strconv"
	"sync"
	"time"

	"go-microservice/metrics"
)

// AuditEvent — событие аудита CRUD-операций.
type AuditEvent struct {
	Timestamp time.Time `json:"timestamp"`
	Action    string    `json:"action"`
	UserID    int       `json:"user_id"`
	Detail    string    `json:"detail,omitempty"`
}

// AuditSink — необязательный получатель батчей аудита.
// Реализуется IntegrationService (выгрузка в MinIO). nil => только stdout.
type AuditSink interface {
	PersistAudit(ctx context.Context, batch []AuditEvent) error
}

// AuditLogger — асинхронный аудит на goroutines + buffered channel.
//
// Отличие от наивного `go logUserAction(...)` из ТЗ: пул воркеров с
// ограниченным буфером вместо неограниченного создания goroutine на каждый
// запрос. Под нагрузкой в десятки тысяч RPS наивный вариант плодит goroutine
// и тонет в syscall'ах записи; здесь канал переполняется предсказуемо, а
// отброшенные события считаются метрикой audit_events_dropped_total.
// Отправка в канал неблокирующая — аудит никогда не тормозит HTTP-ответ.
type AuditLogger struct {
	ch     chan AuditEvent
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	sink   AuditSink
	out    *log.Logger
	errs   *ErrorReporter

	mu         sync.Mutex
	batch      []AuditEvent
	batchMax   int
	flushEvery time.Duration
}

func NewAuditLogger(ctx context.Context, workers, buffer int, flushEvery time.Duration, sink AuditSink, errs *ErrorReporter) *AuditLogger {
	cctx, cancel := context.WithCancel(ctx)
	l := &AuditLogger{
		ch:         make(chan AuditEvent, buffer),
		ctx:        cctx,
		cancel:     cancel,
		sink:       sink,
		out:        log.New(os.Stdout, "[AUDIT] ", log.LstdFlags|log.Lmicroseconds),
		errs:       errs,
		batchMax:   100,
		flushEvery: flushEvery,
	}
	for i := 0; i < workers; i++ {
		l.wg.Add(1)
		go l.worker()
	}
	l.wg.Add(1)
	go l.flusher()
	return l
}

// Log ставит событие в очередь (неблокирующе). Вызывать ПОСЛЕ присвоения ID.
func (l *AuditLogger) Log(action string, userID int, detail string) {
	if l.ctx.Err() != nil {
		metrics.AuditEventsDropped.Inc()
		return
	}
	e := AuditEvent{Timestamp: time.Now().UTC(), Action: action, UserID: userID, Detail: detail}
	select {
	case l.ch <- e:
	default:
		metrics.AuditEventsDropped.Inc()
	}
}

func (l *AuditLogger) worker() {
	defer l.wg.Done()
	for {
		select {
		case e := <-l.ch:
			l.handle(e)
		case <-l.ctx.Done():
			// Дренаж остатков буфера при graceful shutdown.
			for {
				select {
				case e := <-l.ch:
					l.handle(e)
				default:
					return
				}
			}
		}
	}
}

func (l *AuditLogger) handle(e AuditEvent) {
	line, _ := json.Marshal(e)
	l.out.Println(string(line))
	metrics.AuditEventsProcessed.Inc()

	if l.sink == nil {
		return
	}
	l.mu.Lock()
	l.batch = append(l.batch, e)
	full := len(l.batch) >= l.batchMax
	l.mu.Unlock()
	if full {
		l.flush()
	}
}

func (l *AuditLogger) flusher() {
	defer l.wg.Done()
	t := time.NewTicker(l.flushEvery)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			l.flush()
		case <-l.ctx.Done():
			return
		}
	}
}

// flush выгружает накопленный батч в S3. Ошибка не теряется: уходит в
// асинхронный ErrorReporter; сами события уже записаны в stdout.
func (l *AuditLogger) flush() {
	l.mu.Lock()
	batch := l.batch
	l.batch = nil
	l.mu.Unlock()
	if len(batch) == 0 || l.sink == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := l.sink.PersistAudit(ctx, batch); err != nil {
		if l.errs != nil {
			l.errs.Report("audit-upload", err, "batch size "+strconv.Itoa(len(batch)))
		}
		return
	}
	metrics.AuditBatchesUploaded.Inc()
}

// Close останавливает воркеров, дренирует буфер и делает финальный flush.
func (l *AuditLogger) Close() {
	l.cancel()
	l.wg.Wait()
	l.flush()
}

// Notification — уведомление пользователю (в демо — имитация отправки).
type Notification struct {
	UserID  int
	Email   string
	Message string
}

// Notifier — асинхронная "отправка уведомлений": воркер-пул читает канал и
// пишет результат. В проде здесь был бы SMTP/вебхук/очередь; сетевой вызов
// не должен блокировать HTTP-ответ, поэтому он вынесен в goroutine.
type Notifier struct {
	ch     chan Notification
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	out    *log.Logger
}

func NewNotifier(ctx context.Context, workers, buffer int) *Notifier {
	cctx, cancel := context.WithCancel(ctx)
	n := &Notifier{
		ch:     make(chan Notification, buffer),
		ctx:    cctx,
		cancel: cancel,
		out:    log.New(os.Stdout, "[NOTIFY] ", log.LstdFlags|log.Lmicroseconds),
	}
	for i := 0; i < workers; i++ {
		n.wg.Add(1)
		go func() {
			defer n.wg.Done()
			for {
				select {
				case msg := <-n.ch:
					n.out.Printf("отправлено уведомление user_id=%d email=%s: %s", msg.UserID, msg.Email, msg.Message)
					metrics.NotificationsSent.Inc()
				case <-n.ctx.Done():
					for {
						select {
						case msg := <-n.ch:
							n.out.Printf("отправлено уведомление user_id=%d email=%s: %s", msg.UserID, msg.Email, msg.Message)
							metrics.NotificationsSent.Inc()
						default:
							return
						}
					}
				}
			}
		}()
	}
	return n
}

func (n *Notifier) Enqueue(userID int, email, message string) {
	if n.ctx.Err() != nil {
		metrics.NotificationsDropped.Inc()
		return
	}
	select {
	case n.ch <- Notification{UserID: userID, Email: email, Message: message}:
	default:
		metrics.NotificationsDropped.Inc()
	}
}

func (n *Notifier) Close() {
	n.cancel()
	n.wg.Wait()
}

// ErrorReporter — асинхронная обработка ошибок: некритичные сбои (декодирование,
// выгрузка аудита, паники) не тормозят ответ клиенту, а разбираются воркером.
type ErrorReporter struct {
	ch     chan errorEvent
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	out    *log.Logger
}

type errorEvent struct {
	Op      string
	Err     string
	Context string
}

func NewErrorReporter(ctx context.Context, buffer int) *ErrorReporter {
	cctx, cancel := context.WithCancel(ctx)
	r := &ErrorReporter{
		ch:     make(chan errorEvent, buffer),
		ctx:    cctx,
		cancel: cancel,
		out:    log.New(os.Stderr, "[ERROR] ", log.LstdFlags|log.Lmicroseconds),
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		for {
			select {
			case e := <-r.ch:
				r.out.Printf("op=%s err=%s context=%s", e.Op, e.Err, e.Context)
			case <-r.ctx.Done():
				for {
					select {
					case e := <-r.ch:
						r.out.Printf("op=%s err=%s context=%s", e.Op, e.Err, e.Context)
					default:
						return
					}
				}
			}
		}
	}()
	return r
}

func (r *ErrorReporter) Report(op string, err error, ctx string) {
	if err == nil || r.ctx.Err() != nil {
		return
	}
	select {
	case r.ch <- errorEvent{Op: op, Err: err.Error(), Context: ctx}:
	default: // канал переполнен — пишем синхронно, чтобы ошибка не потерялась
		r.out.Printf("op=%s err=%s context=%s (буфер переполнен)", op, err, ctx)
	}
}

func (r *ErrorReporter) Close() {
	r.cancel()
	r.wg.Wait()
}
