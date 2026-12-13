package web

import (
	"net/http"

	"uuid"

	"github.com/fpawel/kudoretro/internal/domain"
)

func validDomainID(value string) bool {
	id, err := uuid.Parse(value)
	return err == nil && id.String() == value
}

func requireFormID(w http.ResponseWriter, r *http.Request, name string) (domain.ID, bool) {
	value := r.FormValue(name)
	if !validDomainID(value) {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return "", false
	}
	return domain.ID(value), true
}

func requireOptionalFormID(w http.ResponseWriter, r *http.Request, name string) (domain.ID, bool) {
	value := r.FormValue(name)
	if value == "" {
		return "", true
	}
	if !validDomainID(value) {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return "", false
	}
	return domain.ID(value), true
}

func requirePathID(w http.ResponseWriter, r *http.Request, name string) (domain.ID, bool) {
	value := r.PathValue(name)
	if !validDomainID(value) {
		status := http.StatusNotFound
		if r.Method == http.MethodPost {
			status = http.StatusBadRequest
		}
		http.Error(w, http.StatusText(status), status)
		return "", false
	}
	return domain.ID(value), true
}
