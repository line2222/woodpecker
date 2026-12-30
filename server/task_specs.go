package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/line2222/woodpecker/db"
)

const maxTaskSpecRequestBytes = 1 << 20

// taskSpecRequest uses pointers so PATCH can distinguish omitted fields from
// explicit values.
type taskSpecRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Content     *string `json:"content"`
}

func decodeTaskSpecRequest(w http.ResponseWriter, r *http.Request, req *taskSpecRequest) (map[string]struct{}, bool) {
	r.Body = http.MaxBytesReader(w, r.Body, maxTaskSpecRequestBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeErr(w, http.StatusRequestEntityTooLarge, "请求正文过大")
		} else {
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return nil, false
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	if err := json.Unmarshal(body, req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return nil, false
	}
	present := make(map[string]struct{}, len(raw))
	for k := range raw {
		present[k] = struct{}{}
	}
	return present, true
}

func validateTaskSpecRequest(req taskSpecRequest) error {
	if req.Name != nil && utf8.RuneCountInString(strings.Join(strings.Fields(*req.Name), " ")) > db.MaxTaskSpecNameRunes {
		return fmt.Errorf("name 最多 %d 个字符", db.MaxTaskSpecNameRunes)
	}
	if req.Description != nil && utf8.RuneCountInString(strings.TrimSpace(*req.Description)) > db.MaxTaskSpecDescriptionRunes {
		return fmt.Errorf("description 最多 %d 个字符", db.MaxTaskSpecDescriptionRunes)
	}
	if req.Content != nil && utf8.RuneCountInString(strings.TrimSpace(*req.Content)) > db.MaxTaskSpecContentRunes {
		return fmt.Errorf("content 最多 %d 个字符", db.MaxTaskSpecContentRunes)
	}
	return nil
}

func writeTaskSpecErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrTaskSpecInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, db.ErrTaskSpecNameConflict):
		writeErr(w, http.StatusConflict, "规范名称已存在")
	case errors.Is(err, db.ErrTaskSpecNotFound):
		writeErr(w, http.StatusNotFound, "task spec not found")
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

func (s *Server) pgListTaskSpecs(w http.ResponseWriter, _ *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	specs, err := pg.ListTaskSpecs()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"specs": specs})
}

func (s *Server) pgGetTaskSpec(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad task spec id")
		return
	}
	spec, err := pg.GetTaskSpec(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if spec == nil {
		writeErr(w, http.StatusNotFound, "task spec not found")
		return
	}
	writeJSON(w, http.StatusOK, spec)
}

func (s *Server) pgCreateTaskSpec(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var req taskSpecRequest
	if _, ok := decodeTaskSpecRequest(w, r, &req); !ok {
		return
	}
	if err := validateTaskSpecRequest(req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	spec, err := pg.CreateTaskSpec(db.TaskSpecInput{
		Name:        stringValue(req.Name),
		Description: stringValue(req.Description),
		Content:     stringValue(req.Content),
	})
	if err != nil {
		writeTaskSpecErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, spec)
}

func (s *Server) pgUpdateTaskSpec(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad task spec id")
		return
	}
	var req taskSpecRequest
	if _, ok := decodeTaskSpecRequest(w, r, &req); !ok {
		return
	}
	if err := validateTaskSpecRequest(req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Name == nil && req.Description == nil && req.Content == nil {
		writeErr(w, http.StatusBadRequest, "至少需要提供 name、description 或 content")
		return
	}
	spec, err := pg.PatchTaskSpec(id, db.TaskSpecPatch{Name: req.Name, Description: req.Description, Content: req.Content})
	if err != nil {
		writeTaskSpecErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, spec)
}

func (s *Server) pgDeleteTaskSpec(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad task spec id")
		return
	}
	deleted, err := pg.DeleteTaskSpec(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !deleted {
		writeErr(w, http.StatusNotFound, "task spec not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}
