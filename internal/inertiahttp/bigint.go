package inertiahttp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
)

const maxSafeInteger = "9007199254740991"

func encodeBigIntegers(values map[string]any, opts []json.Options) error {
	for key, value := range values {
		data, err := json.Marshal(value, opts...)
		if err != nil {
			return fmt.Errorf("inertia: failed to encode %q: %w", key, err)
		}

		data, err = markBigIntegers(data)
		if err != nil {
			return fmt.Errorf("inertia: failed to encode BigInts in %q: %w", key, err)
		}

		values[key] = jsontext.Value(data)
	}

	return nil
}

func markBigIntegers(data []byte) ([]byte, error) {
	decoder := jsontext.NewDecoder(bytes.NewReader(data))

	var output bytes.Buffer

	encoder := jsontext.NewEncoder(&output)

	for {
		token, err := decoder.ReadToken()
		if errors.Is(err, io.EOF) {
			return bytes.TrimSuffix(output.Bytes(), []byte("\n")), nil
		}

		if err != nil {
			return nil, fmt.Errorf("read JSON token: %w", err)
		}

		if token.Kind() == jsontext.KindNumber && isUnsafeInteger(token.String()) {
			err = json.MarshalEncode(encoder, map[string]string{"$bigint": token.String()})
		} else {
			err = encoder.WriteToken(token)
		}

		if err != nil {
			return nil, fmt.Errorf("write JSON token: %w", err)
		}
	}
}

func isUnsafeInteger(number string) bool {
	if strings.ContainsAny(number, ".eE") {
		return false
	}

	digits := strings.TrimPrefix(number, "-")

	return len(digits) > len(maxSafeInteger) ||
		(len(digits) == len(maxSafeInteger) && digits > maxSafeInteger)
}
