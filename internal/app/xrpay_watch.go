package app

import (
	"encoding/json"
	"io"
	"os"
	"time"
)

// The local timer verifies HMAC, sequence and sender time before atomically
// replacing this state file. The shop never needs the Windows signing key.
func xrpayWatchHealthy() bool {
	f, err := os.Open("/var/lib/cardnet-xrwatch/state.json")
	if err != nil {
		return false
	}
	defer f.Close()
	const maxSize = 4096
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	return err == nil && len(data) <= maxSize && xrpayReportHealthy(data, time.Now().Unix())
}

func xrpayReportHealthy(data []byte, now int64) bool {
	var state struct {
		Last        int64  `json:"last"`
		Sent        int64  `json:"last_sent"`
		Status      string `json:"status"`
		Consecutive int    `json:"consecutive"`
		Incident    string `json:"incident"`
	}
	if json.Unmarshal(data, &state) != nil || state.Status != "OK" || state.Consecutive < 2 || state.Incident != "" {
		return false
	}
	// Align with the timer's 210s expiry and maximum 90s Windows clock skew.
	return state.Last > now-210 && state.Last <= now+2 && state.Sent >= state.Last-90 && state.Sent <= state.Last+90
}
