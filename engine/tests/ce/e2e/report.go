// Copyright 2026 TenSafe, Inc.

package e2e

import "encoding/json"

func jsonMarshal(value any) ([]byte, error) {
	body, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(body, '\n'), nil
}
