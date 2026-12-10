package ticket

import "github.com/gofiber/fiber/v2"

// mountExt: rute Fase 2 di bawah /tickets.
func (h *Handler) mountExt(g fiber.Router) {
	g.Post("/:no/estimate", h.submitEstimate)
	g.Post("/:no/approval", h.decide)
	g.Post("/:no/rating", h.rate)
	g.Post("/:no/affected", h.markAffected)
	g.Post("/:no/watch", h.watch)
	g.Delete("/:no/watch", h.watch)
	g.Put("/:no/labels", h.setLabels)
	g.Post("/:no/time", h.addTimeLog)
	g.Delete("/:no/time/:id", h.deleteTimeLog)
	g.Post("/:no/secrets", h.addSecret)
	g.Post("/:no/secrets/:id/reveal", h.revealSecret)
	// Fase 3: relasi tiket.
	g.Post("/:no/links", h.addRelated)
	g.Delete("/:no/links/:other", h.removeRelated)
	g.Post("/:no/merge", h.merge)
	g.Put("/:no/release", h.ticketRelease)
	g.Get("/:no/releases", h.ticketReleaseOptions)
	// Fase 4: "Jadikan artikel" dari tiket Selesai.
	g.Post("/:no/kb-article", h.kbFromTicket)
}
