package notify

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Hub meneruskan sinyal "ada notifikasi baru" ke browser yang sedang terhubung (Server-Sent Events).
// Sumbernya trigger notifications_broadcast (migrasi 00007) lewat LISTEN/NOTIFY, jadi sinyal baru
// terkirim setelah transaksi commit dan tetap jalan bila nanti API berjalan di lebih dari satu proses.
type Hub struct {
	mu   sync.Mutex
	subs map[string]map[chan struct{}]struct{}
	done chan struct{}
}

func NewHub() *Hub {
	return &Hub{subs: map[string]map[chan struct{}]struct{}{}, done: make(chan struct{})}
}

// Done tertutup saat Listen berhenti (server dimatikan); stream yang terbuka ikut selesai.
func (h *Hub) Done() <-chan struct{} { return h.done }

// Subscribe: kanal yang menerima sinyal untuk satu user. Panggil fungsi yang dikembalikan saat selesai.
func (h *Hub) Subscribe(userID string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	if h.subs[userID] == nil {
		h.subs[userID] = map[chan struct{}]struct{}{}
	}
	h.subs[userID][ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs[userID], ch)
		if len(h.subs[userID]) == 0 {
			delete(h.subs, userID)
		}
		h.mu.Unlock()
	}
}

// Publish memberi sinyal ke semua koneksi user. Sinyal yang belum dibaca tidak menumpuk (kanal berukuran 1).
func (h *Hub) Publish(userID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[userID] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Listen menjalankan LISTEN notifications sampai ctx selesai, dan menyambung ulang bila koneksi putus.
func (h *Hub) Listen(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) {
	defer close(h.done)
	for ctx.Err() == nil {
		if err := h.listenOnce(ctx, pool); err != nil && ctx.Err() == nil {
			log.Warn("notify: LISTEN terputus, menyambung ulang", "err", err)
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
			}
		}
	}
}

func (h *Hub) listenOnce(ctx context.Context, pool *pgxpool.Pool) error {
	pc, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	// Koneksi dengan LISTEN aktif dilepas dari pool dan ditutup saat selesai.
	conn := pc.Hijack()
	defer conn.Close(context.Background())
	if _, err := conn.Exec(ctx, "LISTEN notifications"); err != nil {
		return err
	}
	for {
		n, err := conn.WaitForNotification(ctx)
		if err != nil {
			return err
		}
		h.Publish(n.Payload)
	}
}
