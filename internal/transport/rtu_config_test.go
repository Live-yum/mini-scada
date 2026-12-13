package transport

import (
	"encoding/json"
	"runtime"
	"testing"
)

func TestRTUConfigurationAndPointValidation(t *testing.T) {
	port := "COM1"
	if runtime.GOOS != "windows" {
		port = "/dev/ttyS0"
	}
	options, _ := json.Marshal(map[string]any{"serialPort": port, "baudRate": 9600, "dataBits": 8, "parity": "even", "stopBits": 1, "timeoutMs": 1000, "frameDelayMs": 0})
	if _, err := canonicalOptions("modbus_rtu", options); err != nil {
		t.Fatal(err)
	}
	point := json.RawMessage(`{"unit":1,"area":"holding","address":100,"type":"float32","order":"ABCD"}`)
	if _, key, err := canonicalSource("modbus_rtu", "float32", point); err != nil || key == "" {
		t.Fatalf("source: %q %v", key, err)
	}
	if _, _, err := canonicalSource("modbus_rtu", "bool", point); err == nil {
		t.Fatal("type mismatch accepted")
	}
}
