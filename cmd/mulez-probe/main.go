// Command mulez-probe sends a single eD2k hello for protocol debugging.
package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"time"

	"mulez/internal/ed2k"
	"mulez/internal/hash"
	"mulez/internal/wire"
)

func main() {
	addr := flag.String("addr", "", "peer address host:port")
	tagsMode := flag.String("tags", "full", "none|name|full")
	serverInfo := flag.Bool("server-info", true, "append server IP/port")
	flag.Parse()
	if *addr == "" {
		flag.Usage()
		os.Exit(2)
	}
	conn, err := net.DialTimeout("tcp", *addr, 5*time.Second)
	if err != nil {
		fmt.Println("dial:", err)
		os.Exit(1)
	}
	defer conn.Close()

	var tags []wire.Tag
	switch *tagsMode {
	case "name":
		tags = []wire.Tag{wire.NewTagString(ed2k.TagClientName, "MuleZ-probe")}
	case "full":
		tags = []wire.Tag{
			wire.NewTagString(ed2k.TagClientName, "MuleZ-probe"),
			wire.NewTagUint32(ed2k.TagClientVersion, 0x3C),
			wire.NewTagUint32(ed2k.TagClientUDPPorts, 12005),
			wire.NewTagUint32(ed2k.TagClientMisc1, 0),
			wire.NewTagUint32(ed2k.TagClientMisc2, 0),
			wire.NewTagUint32(ed2k.TagClientEMuleVer, (uint32(ed2k.SoftwareAMule)<<24)|0x00010000),
		}
	}
	h := ed2k.Hello{
		UserHash: hash.Sum([]byte("MuleZ probe")),
		ClientID: ed2k.HighIDFromIP(net.ParseIP("192.0.2.37")),
		Port:     12002,
		Tags:     tags,
	}
	if *serverInfo {
		h.ServerIP = net.IPv4zero
	}
	payload, err := h.Marshal()
	if err != nil {
		panic(err)
	}
	raw, _ := (&wire.Packet{Protocol: wire.ProtocolED2K, Opcode: ed2k.OpHello, Payload: payload}).MarshalTCP()
	if _, err := conn.Write(raw); err != nil {
		fmt.Println("write:", err)
		os.Exit(1)
	}
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	p, err := wire.ReadTCP(conn)
	if err != nil {
		fmt.Println("read:", err)
		os.Exit(1)
	}
	fmt.Printf("reply protocol=0x%02X opcode=0x%02X bytes=%d\n", p.Protocol, p.Opcode, len(p.Payload))
}
