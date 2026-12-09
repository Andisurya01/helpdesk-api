package ticket

import (
	"slices"
	"testing"
)

var (
	superAdmin = Actor{UserID: "sa", Internal: true, InternalRole: "super_admin"}
	developer  = Actor{UserID: "dev", Internal: true, InternalRole: "developer"}
	clientAdm  = Actor{UserID: "adm", ClientRole: "admin"}
	member     = Actor{UserID: "mem", ClientRole: "member"}
	viewer     = Actor{UserID: "view", ClientRole: "viewer"}
)

func TestCheckTransition(t *testing.T) {
	cases := []struct {
		name         string
		a            Actor
		from, to     string
		reason       string
		allowed      bool
		noteRequired bool
		closeReason  string
	}{
		{"klien: sudah beres", member, "ready_for_uat", "resolved", "", true, false, "client_confirmed"},
		{"klien: masih bermasalah wajib keterangan", member, "ready_for_uat", "in_progress", "", true, true, ""},
		{"klien: tutup kapan saja dengan alasan", clientAdm, "new", "resolved", "", true, true, "client_closed"},
		{"klien tidak bisa memindah ke ditinjau", member, "new", "triage", "", false, false, ""},
		{"klien tidak bisa membuka ulang", member, "resolved", "in_progress", "", false, false, ""},
		{"pemantau tidak bisa apa pun", viewer, "ready_for_uat", "resolved", "", false, false, ""},
		{"dev: baru ke ditinjau", developer, "new", "triage", "", true, false, ""},
		{"dev: tidak boleh lompat ke Siap UAT dari baru", developer, "new", "ready_for_uat", "", false, false, ""},
		{"dev: selesai langsung (pertanyaan)", developer, "triage", "resolved", "", true, false, "developer_resolved"},
		{"dev: batal tanpa alasan = invalid", developer, "new", "cancelled", "", true, false, "invalid"},
		{"dev: batal karena duplikat", superAdmin, "triage", "cancelled", "duplicate", true, false, "duplicate"},
		{"dev: alasan batal tak dikenal ditolak", developer, "new", "cancelled", "client_confirmed", false, false, ""},
		{"dev: buka ulang tiket selesai", developer, "resolved", "in_progress", "", true, false, ""},
		{"dev: estimasi ke menunggu persetujuan belum ada (fase 2)", developer, "estimating", "awaiting_approval", "", false, false, ""},
		{"status sama bukan perpindahan", developer, "triage", "triage", "", false, false, ""},
		{"status tak dikenal", developer, "new", "hilang", "", false, false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := CheckTransition(c.a, c.from, c.to, c.reason)
			if r.Allowed != c.allowed || r.NoteRequired != c.noteRequired || r.CloseReason != c.closeReason {
				t.Fatalf("dapat %+v", r)
			}
		})
	}
}

func TestPermissionsFor(t *testing.T) {
	p := PermissionsFor(member, "ready_for_uat")
	if !p.Reply || p.InternalNote || p.Assign {
		t.Fatalf("izin anggota salah: %+v", p)
	}
	if !slices.Equal(p.Transitions, []string{"in_progress", "resolved"}) || !slices.Equal(p.NoteRequired, []string{"in_progress"}) {
		t.Fatalf("tombol UAT salah: %+v", p)
	}
	if p := PermissionsFor(viewer, "new"); p.Reply || len(p.Transitions) != 0 {
		t.Fatalf("pemantau tidak boleh membalas/mengubah: %+v", p)
	}
	if p := PermissionsFor(member, "resolved"); p.Reply {
		t.Fatal("klien tidak membalas tiket yang sudah ditutup")
	}
	if p := PermissionsFor(developer, "resolved"); !p.Reply || !p.InternalNote || !slices.Contains(p.Transitions, "in_progress") {
		t.Fatalf("izin developer salah: %+v", p)
	}
}

func TestStatusAfterClientReply(t *testing.T) {
	if s, ok := StatusAfterClientReply("need_info"); !ok || s != "triage" {
		t.Fatal("jawaban klien harus mengembalikan ke ditinjau")
	}
	if _, ok := StatusAfterClientReply("in_progress"); ok {
		t.Fatal("status lain tidak berubah")
	}
}

func TestValidasiBuat(t *testing.T) {
	in := CreateInput{ClientProductID: "x", Type: "bug", Title: "  Ok  ", Description: "isi"}
	in.Normalize()
	err, _ := in.Validate().(FieldErrors)
	if in.Priority != "medium" || in.Title != "Ok" {
		t.Fatalf("normalisasi salah: %+v", in)
	}
	for _, k := range []string{"title", "steps", "expected", "actual"} {
		if err[k] == "" {
			t.Errorf("kolom %s seharusnya error", k)
		}
	}
	q := CreateInput{ClientProductID: "x", Type: "question", Priority: "low", Title: "Cara ekspor laporan", Description: "Bagaimana?"}
	if err := q.Validate(); err != nil {
		t.Fatalf("pertanyaan tanpa langkah harus sah: %v", err)
	}
	q.Environment = "dev"
	if err := q.Validate(); err == nil {
		t.Fatal("lingkungan tak dikenal harus ditolak")
	}
}

func TestPenyamaranTimSupport(t *testing.T) {
	id, name, internal, client := "u1", "Rina Developer", "internal", "client"
	if p := person(member, &id, &name, &internal, nil); p.Name != "Tim Support" || p.ID != nil || !p.Support {
		t.Fatalf("klien harus melihat Tim Support: %+v", p)
	}
	if p := person(developer, &id, &name, &internal, nil); p.Name != name || p.ID == nil {
		t.Fatalf("internal melihat nama asli: %+v", p)
	}
	if p := person(member, &id, &name, &client, nil); p.Name != name || p.Support {
		t.Fatalf("sesama klien terlihat apa adanya: %+v", p)
	}
	label := "Widget"
	if p := person(member, nil, nil, nil, &label); p.Name != "Widget" {
		t.Fatal("pelapor tanpa akun memakai label")
	}
}
