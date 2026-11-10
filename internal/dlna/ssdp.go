package dlna

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"golang.org/x/net/ipv4"
)

const ssdpServer = "Linux/1.0 UPnP/1.0 MuleZ/1.0"

func (s *Server) startSSDP(ctx context.Context) error {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 1900})
	if err != nil {
		return err
	}
	pc := ipv4.NewPacketConn(conn)
	_ = pc.SetControlMessage(ipv4.FlagInterface, true)
	group := &net.UDPAddr{IP: net.ParseIP(ssdpAddr[:strings.IndexByte(ssdpAddr, ':')])}
	ifaces, _ := net.Interfaces()
	for i := range ifaces {
		ifi := ifaces[i]
		if ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagMulticast == 0 {
			continue
		}
		if err := pc.JoinGroup(&ifi, group); err != nil {
			s.log.Debug("DLNA SSDP join failed", "iface", ifi.Name, "err", err)
		}
	}
	s.mu.Lock()
	s.udp = conn
	s.packet = pc
	s.mu.Unlock()
	s.sendAlive()

	s.wg.Add(2)
	go s.ssdpReadLoop(ctx, conn)
	go s.ssdpNotifyLoop(ctx)
	return nil
}

func (s *Server) ssdpReadLoop(ctx context.Context, conn *net.UDPConn) {
	defer s.wg.Done()
	buf := make([]byte, 8192)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			select {
			case <-ctx.Done():
				return
			default:
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		msg := string(buf[:n])
		if !strings.HasPrefix(strings.ToUpper(msg), "M-SEARCH ") {
			continue
		}
		st := ssdpHeader(msg, "ST")
		if st == "" {
			continue
		}
		base, _ := s.base()
		udn := s.udn()
		targets := ssdpTargets(st, udn)
		for _, target := range targets {
			resp := fmt.Sprintf("HTTP/1.1 200 OK\r\nCACHE-CONTROL: max-age=%d\r\nDATE: %s\r\nEXT:\r\nLOCATION: %s/rootDesc.xml\r\nSERVER: %s\r\nST: %s\r\nUSN: %s\r\n\r\n",
				maxAge, time.Now().UTC().Format(http.TimeFormat), base, ssdpServer, target, ssdpUSN(udn, target))
			_, _ = conn.WriteToUDP([]byte(resp), src)
		}
	}
}

func (s *Server) ssdpNotifyLoop(ctx context.Context) {
	defer s.wg.Done()
	t := time.NewTicker(15 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.sendAlive()
		}
	}
}

func (s *Server) sendAlive() {
	s.mu.RLock()
	conn := s.udp
	s.mu.RUnlock()
	if conn == nil {
		return
	}
	base, _ := s.base()
	udn := s.udn()
	for _, target := range ssdpTargets("ssdp:all", udn) {
		msg := fmt.Sprintf("NOTIFY * HTTP/1.1\r\nHOST: %s\r\nCACHE-CONTROL: max-age=%d\r\nLOCATION: %s/rootDesc.xml\r\nNT: %s\r\nNTS: ssdp:alive\r\nSERVER: %s\r\nUSN: %s\r\n\r\n",
			ssdpAddr, maxAge, base, target, ssdpServer, ssdpUSN(udn, target))
		_, _ = conn.WriteToUDP([]byte(msg), mustUDPAddr(ssdpAddr))
	}
}

func (s *Server) sendByeBye() {
	s.mu.RLock()
	conn := s.udp
	s.mu.RUnlock()
	if conn == nil {
		return
	}
	udn := s.udn()
	for _, target := range ssdpTargets("ssdp:all", udn) {
		msg := fmt.Sprintf("NOTIFY * HTTP/1.1\r\nHOST: %s\r\nNT: %s\r\nNTS: ssdp:byebye\r\nUSN: %s\r\n\r\n",
			ssdpAddr, target, ssdpUSN(udn, target))
		_, _ = conn.WriteToUDP([]byte(msg), mustUDPAddr(ssdpAddr))
	}
}

func ssdpTargets(st, udn string) []string {
	switch st {
	case "ssdp:all":
		return []string{"upnp:rootdevice", udn, "urn:schemas-upnp-org:device:MediaServer:1", "urn:schemas-upnp-org:service:ContentDirectory:1"}
	case "upnp:rootdevice", udn, "urn:schemas-upnp-org:device:MediaServer:1", "urn:schemas-upnp-org:service:ContentDirectory:1", "urn:schemas-upnp-org:service:ConnectionManager:1":
		return []string{st}
	default:
		return []string{st}
	}
}

func ssdpUSN(udn, target string) string {
	if target == udn {
		return udn
	}
	return udn + "::" + target
}

func ssdpHeader(msg, key string) string {
	for _, line := range strings.Split(msg, "\r\n") {
		i := strings.IndexByte(line, ':')
		if i < 0 {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(line[:i]), key) {
			return strings.TrimSpace(line[i+1:])
		}
	}
	return ""
}

func mustUDPAddr(s string) *net.UDPAddr {
	a, _ := net.ResolveUDPAddr("udp4", s)
	return a
}
