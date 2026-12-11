package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const maxBodyBytes = 1 << 20 // 1 MiB

// ErrorResponse is the body of every error response.
type ErrorResponse struct {
	Error string `json:"error" example:"order not found"`
}

// protojson with snake_case names and zero values included, so clients always
// see every field (e.g. "reserved": 0, "items": []).
var marshaller = protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}

func writeProto(w http.ResponseWriter, code int, m proto.Message) {
	b, err := marshaller.Marshal(m)
	if err != nil {
		log.Printf("marshal response: %v", err)
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	w.Write(b)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, ErrorResponse{Error: msg})
}

// HTTPStatus maps a gRPC status code to an HTTP status code.
func HTTPStatus(c codes.Code) int {
	switch c {
	case codes.OK:
		return http.StatusOK
	case codes.InvalidArgument, codes.OutOfRange:
		return http.StatusBadRequest
	case codes.Unauthenticated:
		return http.StatusUnauthorized
	case codes.PermissionDenied:
		return http.StatusForbidden
	case codes.NotFound:
		return http.StatusNotFound
	case codes.AlreadyExists, codes.FailedPrecondition, codes.Aborted:
		return http.StatusConflict
	case codes.ResourceExhausted:
		return http.StatusTooManyRequests
	case codes.Unavailable:
		return http.StatusServiceUnavailable
	case codes.DeadlineExceeded:
		return http.StatusGatewayTimeout
	default:
		return http.StatusInternalServerError
	}
}

// writeGRPCError converts a downstream error into a JSON error response.
// Internal details are logged, never returned to the client.
func writeGRPCError(w http.ResponseWriter, err error) {
	st := status.Convert(err)
	code := HTTPStatus(st.Code())
	msg := st.Message()
	switch code {
	case http.StatusInternalServerError:
		log.Printf("downstream error: %v", err)
		msg = "internal server error"
	case http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		log.Printf("downstream unavailable: %v", err)
		msg = "service temporarily unavailable"
	}
	writeError(w, code, msg)
}

// decodeJSON reads a JSON body (max 1 MiB). If optional is true an empty body is accepted.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any, optional bool) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	err := json.NewDecoder(r.Body).Decode(dst)
	if err == nil || (optional && errors.Is(err, io.EOF)) {
		return true
	}
	writeError(w, http.StatusBadRequest, "invalid request body")
	return false
}

// pagination reads ?page= and ?limit= (defaults 1 and 10, limit capped at 100).
func pagination(r *http.Request) (int32, int32) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 10
	}
	if limit > 100 {
		limit = 100
	}
	return int32(page), int32(limit)
}
