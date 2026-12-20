//go:build binary_log

package logging

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"

	"github.com/stergiotis/boxer/public/observability/eh/eb"
)

const hasBinaryLog = true

func UnmarshallZerologMsg(msg []byte) (v any, err error) {
	j, err := zerologCborToJson(msg)
	if err != nil {
		return nil, eb.Build().Bytes("msg", msg).Errorf("unable to unmarshall cbor zerolog msg: %w", err)
	}
	if err = json.UnmarshalDecode(jsontext.NewDecoder(bytes.NewReader(j)), &v, json.DefaultOptionsV2()); err != nil {
		return nil, eb.Build().Bytes("msg", msg).Errorf("unable to decode transcoded cbor zerolog msg: %w", err)
	}
	return v, nil
}

func convertToCBOR(msg []byte) (retr []byte, err error) {
	retr = msg
	return
}
