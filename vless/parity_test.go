// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

package main

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
)

// TestNGParity translates plugin configs that AsteriskBOX compiled from
// vless:// links (one JSON object per line in VLESS_PARITY_IN) and writes the
// Xray settings and streamSettings to VLESS_PARITY_OUT, for comparison with
// what AsteriskNG generates for the same links. Skipped unless both are set.
func TestNGParity(t *testing.T) {
	input, output := os.Getenv("VLESS_PARITY_IN"), os.Getenv("VLESS_PARITY_OUT")
	if input == "" || output == "" {
		t.Skip("VLESS_PARITY_IN and VLESS_PARITY_OUT are not set")
	}
	source, err := os.Open(input)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	target, err := os.Create(output)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	scanner := bufio.NewScanner(source)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	encoder := json.NewEncoder(target)
	for scanner.Scan() {
		var record struct {
			Link   string          `json:"link"`
			Config json.RawMessage `json:"config"`
			Error  string          `json:"error"`
		}
		if err = json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		result := map[string]any{"link": record.Link}
		var config Config
		switch {
		case record.Error != "":
			result["error"] = record.Error
		case json.Unmarshal(record.Config, &config) != nil:
			result["error"] = "plugin config does not parse"
		default:
			if err = config.validate(); err != nil {
				result["error"] = err.Error()
				break
			}
			outbound, translateErr := translateOutbound(config.Outbound, config.Dial)
			if translateErr != nil {
				result["error"] = translateErr.Error()
				break
			}
			result["settings"] = outbound["settings"]
			result["streamSettings"] = outbound["streamSettings"]
		}
		if err = encoder.Encode(result); err != nil {
			t.Fatal(err)
		}
	}
	if err = scanner.Err(); err != nil {
		t.Fatal(err)
	}
}
