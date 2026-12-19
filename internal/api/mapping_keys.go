package api

import (
	"net/http"
	"strconv"

	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/service"
)

type mappingKeyInput struct {
	Name      string `json:"name"`
	PublicKey string `json:"public_key"`
}

func (h *handler) listMappingKeys(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	keys, err := h.Service.MappingKeys(r.Context(), r.PathValue("id"), sess.Username)
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": keys})
}

func (h *handler) addMappingKey(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	var in mappingKeyInput
	if !decodeJSON(w, r, &in) {
		return
	}
	key, err := h.Service.AddMappingKey(r.Context(), r.PathValue("id"), sess.Username, in.Name, []byte(in.PublicKey))
	if err != nil {
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "mapping.key.add", "mapping", r.PathValue("id"), "success", map[string]any{"key": key.Name, "fingerprint": key.Fingerprint})
	writeJSON(w, http.StatusCreated, key)
}

func (h *handler) deleteMappingKey(w http.ResponseWriter, r *http.Request, sess model.WebSession, _ model.User) {
	keyID, err := strconv.ParseInt(r.PathValue("keyID"), 10, 64)
	if err != nil {
		h.writeServiceError(w, service.ErrInvalid)
		return
	}
	if err := h.Service.DeleteMappingKey(r.Context(), r.PathValue("id"), sess.Username, keyID); err != nil {
		h.writeServiceError(w, err)
		return
	}
	h.audit(r, sess.Username, "mapping.key.delete", "mapping", r.PathValue("id"), "success", map[string]any{"key_id": keyID})
	w.WriteHeader(http.StatusNoContent)
}
