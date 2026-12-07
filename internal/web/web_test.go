package web

import (
	"encoding/json"
	"testing"

	"github.com/Pirato-ttv/NXRLS-Relay/internal/relay"
	"github.com/Pirato-ttv/NXRLS-Relay/internal/srtla"
)

// The NOALBS "SrtLiveServer" parser needs every one of these fields, or it
// treats the stream as offline (see src/stream_servers/sls.rs in NOALBS).
func TestNOALBSFieldsComplete(t *testing.T) {
	required := []string{"bitrate", "bytesRcvDrop", "bytesRcvLoss", "mbpsBandwidth", "mbpsRecvRate",
		"msRcvBuf", "pktRcvDrop", "pktRcvLoss", "rtt", "uptime"}
	resp0 := map[string]any{"status": "ok"}
	addStats(resp0, relay.Sample{Kbps: 5000, RTTMs: 20}, 10, 0, &srtla.GroupStats{Links: []srtla.LinkStats{{Addr: "1.2.3.4:5", Kbps: 5000}}})
	b, _ := json.Marshal(resp0)
	var resp struct {
		Publishers map[string]map[string]any `json:"publishers"`
		Publisher  map[string]any            `json:"publisher"`
	}
	if err := json.Unmarshal(b, &resp); err != nil {
		t.Fatal(err)
	}
	for _, f := range required {
		if _, ok := resp.Publishers["live"][f]; !ok {
			t.Errorf("SrtLiveServer field %q missing", f)
		}
	}
	for _, f := range []string{"bitrate", "buffer", "dropped_pkts", "uptime"} {
		if _, ok := resp.Publisher[f]; !ok {
			t.Errorf("OpenIRL field %q missing", f)
		}
	}
}
