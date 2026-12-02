package inertiahttp

import (
	"bytes"
	"errors"
	"fmt"
	"io"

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

	var (
		output []byte
		copied int
	)

	for {
		start := int(decoder.InputOffset())

		token, err := decoder.ReadToken()
		if errors.Is(err, io.EOF) {
			if output == nil {
				return data, nil
			}

			return append(output, data[copied:]...), nil
		}

		if err != nil {
			return nil, fmt.Errorf("read JSON token: %w", err)
		}

		if token.Kind() != jsontext.KindNumber {
			continue
		}

		end := int(decoder.InputOffset())

		number := bytes.TrimLeft(data[start:end], " \r\n\t,:")
		if !isUnsafeInteger(number) {
			continue
		}

		if output == nil {
			output = make([]byte, 0, len(data)+len(data)/2)
		}

		// The decoder has already validated the number, so its digits can be
		// copied into the marker without JSON string escaping.
		output = append(output, data[copied:end-len(number)]...)
		output = append(output, `{"$bigint":"`...)
		output = append(output, number...)
		output = append(output, `"}`...)
		copied = end
	}
}

func isUnsafeInteger(number []byte) bool {
	digits := bytes.TrimPrefix(number, []byte("-"))

	return (len(digits) > len(maxSafeInteger) ||
		(len(digits) == len(maxSafeInteger) && bytes.Compare(digits, []byte(maxSafeInteger)) > 0)) &&
		!bytes.ContainsAny(number, ".eE")
}
