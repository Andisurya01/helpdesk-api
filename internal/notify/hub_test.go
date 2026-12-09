package notify

import "testing"

func TestHubHanyaKeUserYangSama(t *testing.T) {
	h := NewHub()
	a1, stopA1 := h.Subscribe("a")
	a2, stopA2 := h.Subscribe("a")
	b, stopB := h.Subscribe("b")
	defer stopB()

	h.Publish("a")
	h.Publish("a") // sinyal kedua tidak menumpuk dan tidak memblokir
	for i, ch := range []<-chan struct{}{a1, a2} {
		select {
		case <-ch:
		default:
			t.Fatalf("koneksi %d user a tidak menerima sinyal", i+1)
		}
	}
	select {
	case <-b:
		t.Fatal("user b menerima sinyal milik user a")
	default:
	}
	stopA1()
	stopA2()
	if len(h.subs) != 1 {
		t.Fatalf("langganan yang sudah selesai masih tersimpan: %d", len(h.subs))
	}
}
