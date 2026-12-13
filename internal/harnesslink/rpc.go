package harnesslink

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
)

type params struct {
	Target    string `json:"target,omitempty"`
	Profile   string `json:"profile_id,omitempty"`
	Operation string `json:"operation_id,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type response struct {
	ID     json.RawMessage `json:"id"`
	Result any             `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

func decode(body []byte, dst any) bool {
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return false
	}
	return d.Decode(new(json.RawMessage)) == io.EOF
}

func dispatch(ctx context.Context, in request) (any, error) {
	var p params
	if !decode(in.Params, &p) {
		return nil, ErrInput
	}
	if in.Method == "describe" {
		if p != (params{}) {
			return nil, ErrInput
		}
		return map[string]int{"version": Version}, nil
	}
	if DeepLink(p.Target) == "" || len(p.Profile) == 0 || len(p.Profile) > 128 || strings.TrimSpace(p.Profile) != p.Profile || strings.ContainsAny(p.Profile, "\x00\r\n") {
		return nil, ErrInput
	}
	switch in.Method {
	case "claim":
		if p.Operation != "" || p.Reason != "" {
			return nil, ErrInput
		}
		return claim(ctx, p)
	case "commit":
		if len(p.Operation) != 32 || p.Reason != "" {
			return nil, ErrInput
		}
		return map[string]bool{"connected": true}, commit(p)
	case "abort":
		if len(p.Operation) != 32 {
			return nil, ErrInput
		}
		return map[string]bool{"aborted": true}, abort(p)
	default:
		return nil, ErrInput
	}
}

// Serve keeps the handoff on its caller's stdio and never starts the daemon
// or writes another client's configuration.
func Serve(input io.Reader, output io.Writer) error {
	scan := bufio.NewScanner(input)
	scan.Buffer(make([]byte, 4096), 64<<10)
	out := json.NewEncoder(output)
	for scan.Scan() {
		var in request
		var result any
		err := error(ErrInput)
		if decode(scan.Bytes(), &in) && len(in.ID) != 0 {
			result, err = dispatch(context.Background(), in)
		}
		res := response{ID: in.ID, Result: result}
		if err != nil {
			res.Result = nil
			res.Error = &rpcError{Code: err.Error(), Message: err.Error()}
		}
		if err := out.Encode(res); err != nil {
			return err
		}
	}
	return scan.Err()
}
