package secondopinionadapt

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	maxReviewBodyBytes = 512 << 10
	maxPolicyBodyBytes = 64 << 10
)

func (client *Client) serve(out http.ResponseWriter, req *http.Request) {
	ctx := req.Context()
	slot, ok := client.installation(ctx)
	if !ok {
		http.NotFound(out, req)
		return
	}
	if !assistantwire.DeviceRequest(req) {
		apierr.Write(out, http.StatusForbidden, errors.New("review not allowed"))
		return
	}
	ctx = context.WithValue(ctx, reviewInstallation{}, slot)
	var result any
	var err error
	switch {
	case req.URL.Path == reviewPath:
		var input assistantwire.SecondOpinionRequest
		if err = decodeStrictJSON(out, req.Body, maxReviewBodyBytes, &input); err == nil {
			if input.Lang == "" {
				input.Lang = req.Header.Get("Accept-Language")
			}
			result, err = client.Review(ctx, assistantwire.SecondOpinionCaller{FromHTTP: true}, input)
		} else {
			err = invalidRequest(err.Error())
		}
	case req.Method == http.MethodPut:
		var policy assistantwire.SecondOpinionPolicy
		if err = decodeStrictJSON(out, req.Body, maxPolicyBodyBytes, &policy); err == nil {
			result, err = client.SavePolicy(ctx, policy)
		} else {
			err = invalidRequest(err.Error())
		}
	case req.URL.Path == assistantwire.SecondOpinionPath+"/policy":
		result = client.loadPolicy(ctx)
	default:
		result, err = client.status(ctx)
	}
	if err != nil {
		writePortErr(out, err)
		return
	}
	apierr.WriteJSON(out, result)
}

func invalidRequest(message string) error {
	return &assistantwire.SecondOpinionError{Code: assistantwire.SecondOpinionErrInvalidRequest, Message: message, HTTPStatus: http.StatusBadRequest}
}

func decodeStrictJSON(w http.ResponseWriter, body io.ReadCloser, maxBytes int64, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, body, maxBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("unexpected trailing JSON content")
	}
	return nil
}

func writePortErr(w http.ResponseWriter, err error) {
	var se *assistantwire.SecondOpinionError
	if errors.As(err, &se) {
		writeSecondOpinionErr(w, se)
		return
	}
	apierr.Write(w, http.StatusInternalServerError, err)
}

func writeSecondOpinionErr(w http.ResponseWriter, se *assistantwire.SecondOpinionError) {
	status := se.HTTPStatus
	if status < 400 {
		status = http.StatusBadRequest
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(se)
}
