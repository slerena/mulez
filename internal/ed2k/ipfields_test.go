package ed2k

import (
	"bytes"
	"net"
	"testing"

	"mulez/internal/hash"
)

func TestIPFieldsUseNetworkOrder(t *testing.T) {
	ip := net.ParseIP("83.32.175.213")
	want := []byte{83, 32, 175, 213}

	sources := FoundSources{
		Hash:    hash.Sum([]byte("ip-fields")),
		Sources: []Source{{ClientID: HighIDFromIP(ip), Port: 12000}},
	}.Marshal()
	if got := sources[17:21]; !bytes.Equal(got, want) {
		t.Fatalf("OP_FOUNDSOURCES IP = %v, want %v", got, want)
	}
	parsedSources, err := ParseFoundSources(sources)
	if err != nil || IPFromHighID(parsedSources.Sources[0].ClientID).String() != ip.String() {
		t.Fatalf("FoundSources round-trip: %+v, %v", parsedSources, err)
	}

	serverList := ServerList{Servers: []ServerAddr{{IP: ip, Port: 4725}}}.Marshal()
	if got := serverList[1:5]; !bytes.Equal(got, want) {
		t.Fatalf("OP_SERVERLIST IP = %v, want %v", got, want)
	}
	parsedList, err := ParseServerList(serverList)
	if err != nil || !parsedList.Servers[0].IP.Equal(ip) {
		t.Fatalf("ServerList round-trip: %+v, %v", parsedList, err)
	}

	ident, _ := ServerIdent{Hash: hash.Sum([]byte("ident")), IP: ip, Port: 4725}.Marshal()
	if got := ident[16:20]; !bytes.Equal(got, want) {
		t.Fatalf("OP_SERVERIDENT IP = %v, want %v", got, want)
	}
	parsedIdent, err := ParseServerIdent(ident)
	if err != nil || !parsedIdent.IP.Equal(ip) {
		t.Fatalf("ServerIdent round-trip: %+v, %v", parsedIdent, err)
	}

	callback := CallbackIncoming{IP: ip, Port: 12000}.Marshal()
	if got := callback[:4]; !bytes.Equal(got, want) {
		t.Fatalf("OP_CALLBACKREQUESTED IP = %v, want %v", got, want)
	}
	parsedCallback, err := ParseCallbackIncoming(callback)
	if err != nil || !parsedCallback.IP.Equal(ip) {
		t.Fatalf("Callback round-trip: %+v, %v", parsedCallback, err)
	}
}

func TestIDChangeAndHelloReportedIP(t *testing.T) {
	ip := net.ParseIP("83.32.175.213")
	change := IDChange{ClientID: HighIDFromIP(ip), TCPFlags: 0, ReportedIP: ip}
	parsedChange, err := ParseIDChange(change.Marshal())
	if err != nil || !parsedChange.ReportedIP.Equal(ip) {
		t.Fatalf("IDChange IP = %+v, %v", parsedChange, err)
	}

	hello := Hello{ServerIP: ip, ServerPort: 4725}
	payload, err := hello.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	parsedHello, err := ParseHello(payload)
	if err != nil || !parsedHello.ServerIP.Equal(ip) {
		t.Fatalf("Hello server IP = %+v, %v", parsedHello, err)
	}
}
