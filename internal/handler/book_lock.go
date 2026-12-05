package handler

import (
	"errors"
	"log/slog"
	"net/http"

	companyModule "github.com/naufal/latasya-erp/internal/company"
)

type bookLockData struct {
	Current string // saved lock date, "" when open
	Input   string // date shown in the form
	Error   string
}

func (h *Handler) BookLockPage(w http.ResponseWriter, r *http.Request) {
	current, err := h.Company.LockedThrough(r.Context())
	if err != nil {
		slog.Error("book_lock: get", "error", err)
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	h.render(w, r, "templates/settings/book_lock.html", "Book Lock", bookLockData{Current: current, Input: current})
}

func (h *Handler) UpdateBookLock(w http.ResponseWriter, r *http.Request) {
	date := r.FormValue("locked_through")
	if err := h.Company.LockBooks(r.Context(), companyActor(r), date); err != nil {
		message := "Failed to save the book lock"
		var validation *companyModule.ValidationError
		if errors.As(err, &validation) {
			message = validation.Fields["locked_through"]
		} else {
			slog.Error("book_lock: update", "error", err)
		}
		current, _ := h.Company.LockedThrough(r.Context())
		h.render(w, r, "templates/settings/book_lock.html", "Book Lock", bookLockData{Current: current, Input: date, Error: message})
		return
	}
	if date == "" {
		h.setFlash(w, "Book lock removed")
	} else {
		h.setFlash(w, "Books locked through "+date)
	}
	http.Redirect(w, r, h.BasePath+"/settings/book-lock", http.StatusSeeOther)
}
