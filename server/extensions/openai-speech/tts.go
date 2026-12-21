package openaispeech

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
)

type ttsRequestBody struct {
	Model          string   `json:"model"`
	Input          string   `json:"input"`
	Voice          string   `json:"voice"`
	ResponseFormat string   `json:"response_format"`
	Speed          *float64 `json:"speed,omitempty"`
}

// synthesize calls POST <endpoint> requesting raw mono PCM16LE and streams audio chunks
// to onPCM as they arrive. If an OpenAI-compatible server returns a RIFF/WAVE header
// despite response_format="pcm", the WAV header is stripped transparently and its rate
// is forwarded.
func synthesize(ctx context.Context, client *http.Client, endpoint, key, model, voice, text string, speed *float64, defaultRate int, onPCM func(rate int, pcm []byte) error) error {
	if client == nil {
		client = &http.Client{}
	}
	payload, err := json.Marshal(ttsRequestBody{
		Model:          model,
		Input:          text,
		Voice:          voice,
		ResponseFormat: "pcm",
		Speed:          speed,
	})
	if err != nil {
		return &failure{service: serviceTTS, kind: failFailed, err: err}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return &failure{service: serviceTTS, kind: failInvalidURL, err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}

	resp, err := client.Do(req)
	if err != nil {
		return &failure{service: serviceTTS, kind: failNetwork, err: err}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := readErrorMessage(resp.Body)
		return &failure{
			service: serviceTTS,
			kind:    classifyHTTP(resp.StatusCode, msg),
			status:  resp.StatusCode,
			msg:     msg,
		}
	}

	rate := defaultRate
	headerChecked := false
	var head []byte
	var carry byte
	hasCarry := false

	emit := func(chunk []byte) error {
		if len(chunk) == 0 {
			return nil
		}
		if hasCarry {
			merged := make([]byte, 1+len(chunk))
			merged[0] = carry
			copy(merged[1:], chunk)
			chunk = merged
			hasCarry = false
		}
		if len(chunk)%2 == 1 {
			carry = chunk[len(chunk)-1]
			hasCarry = true
			chunk = chunk[:len(chunk)-1]
		}
		if len(chunk) == 0 {
			return nil
		}
		return onPCM(rate, chunk)
	}

	buf := make([]byte, 8192)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			part := buf[:n]
			if !headerChecked {
				head = append(head, part...)
				off, wavRate, status := inspectWAVHeader(head)
				if status == wavHeaderNeedMore && readErr == nil && len(head) < maxWAVHeaderBytes {
					continue
				}
				headerChecked = true
				if status == wavHeaderReady {
					if wavRate >= minTTSSampleRate && wavRate <= maxTTSSampleRate {
						rate = wavRate
					}
					part = head[off:]
				} else {
					part = head
				}
				head = nil
			}
			if err := emit(part); err != nil {
				return err
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				if !headerChecked && len(head) > 0 {
					part := head
					if off, wavRate, ok := parseWAVHeader(head); ok {
						if wavRate >= minTTSSampleRate && wavRate <= maxTTSSampleRate {
							rate = wavRate
						}
						part = head[off:]
					}
					if err := emit(part); err != nil {
						return err
					}
				}
				return nil
			}
			return &failure{service: serviceTTS, kind: failNetwork, err: readErr}
		}
	}
}
