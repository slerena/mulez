package dlna

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

type soapEnvelope struct {
	Body struct {
		Browse struct {
			ObjectID       string `xml:"ObjectID"`
			BrowseFlag     string `xml:"BrowseFlag"`
			Filter         string `xml:"Filter"`
			StartingIndex  int    `xml:"StartingIndex"`
			RequestedCount int    `xml:"RequestedCount"`
			SortCriteria   string `xml:"SortCriteria"`
		} `xml:"Browse"`
	} `xml:"Body"`
}

type browseResult struct {
	didl     string
	returned int
	total    int
	updateID int
}

func (s *Server) handleDescription(w http.ResponseWriter, r *http.Request) {
	base, _ := s.base()
	udn := s.udn()
	w.Header().Set("Content-Type", "text/xml; charset=\"utf-8\"")
	fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <specVersion><major>1</major><minor>0</minor></specVersion>
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaServer:1</deviceType>
    <friendlyName>%s</friendlyName>
    <manufacturer>MuleZ</manufacturer>
    <manufacturerURL>https://example.invalid/mulez</manufacturerURL>
    <modelDescription>MuleZ DLNA Media Server</modelDescription>
    <modelName>MuleZ</modelName>
    <modelNumber>1.0</modelNumber>
    <serialNumber>%s</serialNumber>
    <UDN>%s</UDN>
    <dlna:X_DLNADOC xmlns:dlna="urn:schemas-dlna-org:device-1-0">DMS-1.50</dlna:X_DLNADOC>
    <presentationURL>%s/</presentationURL>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:ContentDirectory:1</serviceType>
        <serviceId>urn:upnp-org:serviceId:ContentDirectory</serviceId>
        <controlURL>/ctl/ContentDir</controlURL>
        <eventSubURL>/evt/ContentDir</eventSubURL>
        <SCPDURL>/ContentDir.xml</SCPDURL>
      </service>
      <service>
        <serviceType>urn:schemas-upnp-org:service:ConnectionManager:1</serviceType>
        <serviceId>urn:upnp-org:serviceId:ConnectionManager</serviceId>
        <controlURL>/ctl/ConnectionMgr</controlURL>
        <eventSubURL>/evt/ConnectionMgr</eventSubURL>
        <SCPDURL>/ConnectionMgr.xml</SCPDURL>
      </service>
    </serviceList>
  </device>
</root>`, xmlEscape(s.cfg.FriendlyName), xmlEscape(udn), xmlEscape(udn), xmlEscape(base))
}

func (s *Server) udn() string {
	sum := sha1String(s.cfg.FriendlyName + "|" + s.cfg.Root)
	return "uuid:" + formatUUID(sum)
}

func (s *Server) handleContentDirSCPD(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/xml; charset=\"utf-8\"")
	fmt.Fprint(w, contentDirSCPD)
}

func (s *Server) handleConnectionMgrSCPD(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/xml; charset=\"utf-8\"")
	fmt.Fprint(w, connectionMgrSCPD)
}

func (s *Server) handleContentDir(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	action := r.Header.Get("SOAPAction")
	action = strings.Trim(action, `"`)
	action = action[strings.LastIndex(action, "#")+1:]
	switch action {
	case "Browse":
		var env soapEnvelope
		if err := xml.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&env); err != nil {
			soapFault(w, 402, "Invalid Args")
			return
		}
		s.soapBrowse(w, env.Body.Browse.ObjectID, env.Body.Browse.BrowseFlag, env.Body.Browse.StartingIndex, env.Body.Browse.RequestedCount)
	case "GetSearchCapabilities":
		soapResult(w, "ContentDirectory", "GetSearchCapabilities", `<SearchCaps>dc:title</SearchCaps>`)
	case "GetSortCapabilities":
		soapResult(w, "ContentDirectory", "GetSortCapabilities", `<SortCaps>dc:title</SortCaps>`)
	case "GetSystemUpdateID":
		soapResult(w, "ContentDirectory", "GetSystemUpdateID", `<Id>1</Id>`)
	default:
		soapFault(w, 401, "Invalid Action")
	}
}

func (s *Server) soapBrowse(w http.ResponseWriter, objectID, flag string, start, count int) {
	if objectID == "" {
		objectID = "0"
	}
	res, ok := s.browse(objectID, flag, start, count)
	if !ok {
		soapFault(w, 701, "No such object")
		return
	}
	soapResult(w, "ContentDirectory", "Browse", `<Result>`+xmlEscape(res.didl)+`</Result><NumberReturned>`+strconv.Itoa(res.returned)+`</NumberReturned><TotalMatches>`+strconv.Itoa(res.total)+`</TotalMatches><UpdateID>`+strconv.Itoa(res.updateID)+`</UpdateID>`)
}

func (s *Server) browse(objectID, flag string, start, count int) (browseResult, bool) {
	s.mu.RLock()
	idx := s.index
	s.mu.RUnlock()
	if idx == nil {
		return browseResult{}, false
	}
	n := idx.nodes[objectID]
	if n == nil {
		return browseResult{}, false
	}
	res := browseResult{updateID: 1}
	switch flag {
	case "BrowseMetadata":
		res.didl = buildDIDL(nil, n, s.resourceFor)
		res.returned = 1
		res.total = 1
	default:
		children := n.children
		if !n.isDir {
			children = nil
		}
		res.total = len(children)
		if start < 0 {
			start = 0
		}
		if start > len(children) {
			start = len(children)
		}
		end := len(children)
		if count > 0 && start+count < end {
			end = start + count
		}
		page := children[start:end]
		res.returned = len(page)
		res.didl = buildDIDL(page, nil, s.resourceFor)
	}
	return res, true
}

type didlResource struct {
	URL          string
	ProtocolInfo string
	Size         int64
}

func (s *Server) resourceFor(n *mediaNode) didlResource {
	base, _ := s.base()
	if s.cfg.TranscodeVideos && strings.HasPrefix(n.mime, "video/") {
		return didlResource{
			URL:          base + "/Transcode/" + n.id + "/" + urlPathEscape(n.name) + ".ts",
			ProtocolInfo: "http-get:*:video/mp2t:*",
		}
	}
	return didlResource{
		URL:          base + "/MediaItems/" + n.id + "/" + urlPathEscape(n.name),
		ProtocolInfo: "http-get:*:" + n.mime + ":*",
		Size:         n.size,
	}
}

func buildDIDL(children []*mediaNode, self *mediaNode, resource func(*mediaNode) didlResource) string {
	var b strings.Builder
	b.WriteString(`<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/" xmlns:dlna="urn:schemas-dlna-org:metadata-1-0/">`)
	add := func(n *mediaNode) {
		if n.isDir {
			fmt.Fprintf(&b, `<container id="%s" parentID="%s" restricted="1" searchable="0" childCount="%d"><dc:title>%s</dc:title><upnp:class>%s</upnp:class></container>`,
				xmlEscape(n.id), xmlEscape(n.parentID), len(n.children), xmlEscape(n.name), xmlEscape(n.class))
			return
		}
		res := resource(n)
		if res.Size > 0 {
			fmt.Fprintf(&b, `<item id="%s" parentID="%s" restricted="1"><dc:title>%s</dc:title><upnp:class>%s</upnp:class><res protocolInfo="%s" size="%d">%s</res></item>`,
				xmlEscape(n.id), xmlEscape(n.parentID), xmlEscape(n.name), xmlEscape(n.class),
				xmlEscape(res.ProtocolInfo), res.Size, xmlEscape(res.URL))
		} else {
			fmt.Fprintf(&b, `<item id="%s" parentID="%s" restricted="1"><dc:title>%s</dc:title><upnp:class>%s</upnp:class><res protocolInfo="%s">%s</res></item>`,
				xmlEscape(n.id), xmlEscape(n.parentID), xmlEscape(n.name), xmlEscape(n.class),
				xmlEscape(res.ProtocolInfo), xmlEscape(res.URL))
		}
	}
	if self != nil {
		add(self)
	} else {
		for _, n := range children {
			add(n)
		}
	}
	b.WriteString(`</DIDL-Lite>`)
	return b.String()
}

func (s *Server) handleConnectionMgr(w http.ResponseWriter, r *http.Request) {
	action := strings.Trim(r.Header.Get("SOAPAction"), `"`)
	action = action[strings.LastIndex(action, "#")+1:]
	switch action {
	case "GetProtocolInfo":
		soapResult(w, "ConnectionManager", "GetProtocolInfo", `<Source>http-get:*:*:*</Source><Sink></Sink>`)
	case "GetCurrentConnectionIDs":
		soapResult(w, "ConnectionManager", "GetCurrentConnectionIDs", `<ConnectionIDs>0</ConnectionIDs>`)
	case "GetCurrentConnectionInfo":
		soapResult(w, "ConnectionManager", "GetCurrentConnectionInfo", `<RcsID>0</RcsID><AVTransportID>0</AVTransportID><ProtocolInfo></ProtocolInfo><PeerConnectionManager></PeerConnectionManager><PeerConnectionID>-1</PeerConnectionID><Direction>Output</Direction><Status>OK</Status>`)
	default:
		soapFault(w, 401, "Invalid Action")
	}
}

func soapResult(w http.ResponseWriter, service, action, body string) {
	w.Header().Set("Content-Type", "text/xml; charset=\"utf-8\"")
	fmt.Fprintf(w, `<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:%sResponse xmlns:u="urn:schemas-upnp-org:service:%s:1">%s</u:%sResponse></s:Body></s:Envelope>`, action, service, body, action)
}

func soapFault(w http.ResponseWriter, code int, desc string) {
	w.Header().Set("Content-Type", "text/xml; charset=\"utf-8\"")
	w.WriteHeader(http.StatusInternalServerError)
	fmt.Fprintf(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>%d</errorCode><errorDescription>%s</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`, code, xmlEscape(desc))
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func formatUUID(hexString string) string {
	if len(hexString) < 32 {
		return "00000000-0000-0000-0000-000000000000"
	}
	return hexString[0:8] + "-" + hexString[8:12] + "-" + hexString[12:16] + "-" + hexString[16:20] + "-" + hexString[20:32]
}

func sha1String(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

const contentDirSCPD = `<?xml version="1.0" encoding="utf-8"?>
<scpd xmlns="urn:schemas-upnp-org:service-1-0">
<specVersion><major>1</major><minor>0</minor></specVersion>
<actionList>
<action><name>Browse</name><argumentList>
<argument><name>ObjectID</name><direction>in</direction><relatedStateVariable>A_ARG_TYPE_ObjectID</relatedStateVariable></argument>
<argument><name>BrowseFlag</name><direction>in</direction><relatedStateVariable>A_ARG_TYPE_BrowseFlag</relatedStateVariable></argument>
<argument><name>Filter</name><direction>in</direction><relatedStateVariable>A_ARG_TYPE_Filter</relatedStateVariable></argument>
<argument><name>StartingIndex</name><direction>in</direction><relatedStateVariable>A_ARG_TYPE_Index</relatedStateVariable></argument>
<argument><name>RequestedCount</name><direction>in</direction><relatedStateVariable>A_ARG_TYPE_Count</relatedStateVariable></argument>
<argument><name>SortCriteria</name><direction>in</direction><relatedStateVariable>A_ARG_TYPE_SortCriteria</relatedStateVariable></argument>
<argument><name>Result</name><direction>out</direction><relatedStateVariable>A_ARG_TYPE_Result</relatedStateVariable></argument>
<argument><name>NumberReturned</name><direction>out</direction><relatedStateVariable>A_ARG_TYPE_Count</relatedStateVariable></argument>
<argument><name>TotalMatches</name><direction>out</direction><relatedStateVariable>A_ARG_TYPE_Count</relatedStateVariable></argument>
<argument><name>UpdateID</name><direction>out</direction><relatedStateVariable>A_ARG_TYPE_UpdateID</relatedStateVariable></argument>
</argumentList></action>
<action><name>GetSearchCapabilities</name><argumentList><argument><name>SearchCaps</name><direction>out</direction><relatedStateVariable>SearchCapabilities</relatedStateVariable></argument></argumentList></action>
<action><name>GetSortCapabilities</name><argumentList><argument><name>SortCaps</name><direction>out</direction><relatedStateVariable>SortCapabilities</relatedStateVariable></argument></argumentList></action>
<action><name>GetSystemUpdateID</name><argumentList><argument><name>Id</name><direction>out</direction><relatedStateVariable>SystemUpdateID</relatedStateVariable></argument></argumentList></action>
</actionList>
<serviceStateTable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_ObjectID</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_BrowseFlag</name><dataType>string</dataType><allowedValueList><allowedValue>BrowseMetadata</allowedValue><allowedValue>BrowseDirectChildren</allowedValue></allowedValueList></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_Filter</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_Index</name><dataType>ui4</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_Count</name><dataType>ui4</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_SortCriteria</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_Result</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_UpdateID</name><dataType>ui4</dataType></stateVariable>
<stateVariable sendEvents="no"><name>SearchCapabilities</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>SortCapabilities</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>SystemUpdateID</name><dataType>ui4</dataType></stateVariable>
</serviceStateTable>
</scpd>`

const connectionMgrSCPD = `<?xml version="1.0" encoding="utf-8"?>
<scpd xmlns="urn:schemas-upnp-org:service-1-0">
<specVersion><major>1</major><minor>0</minor></specVersion>
<actionList>
<action><name>GetProtocolInfo</name><argumentList><argument><name>Source</name><direction>out</direction><relatedStateVariable>SourceProtocolInfo</relatedStateVariable></argument><argument><name>Sink</name><direction>out</direction><relatedStateVariable>SinkProtocolInfo</relatedStateVariable></argument></argumentList></action>
<action><name>GetCurrentConnectionIDs</name><argumentList><argument><name>ConnectionIDs</name><direction>out</direction><relatedStateVariable>CurrentConnectionIDs</relatedStateVariable></argument></argumentList></action>
<action><name>GetCurrentConnectionInfo</name><argumentList><argument><name>ConnectionID</name><direction>in</direction><relatedStateVariable>A_ARG_TYPE_ConnectionID</relatedStateVariable></argument><argument><name>RcsID</name><direction>out</direction><relatedStateVariable>A_ARG_TYPE_RcsID</relatedStateVariable></argument><argument><name>AVTransportID</name><direction>out</direction><relatedStateVariable>A_ARG_TYPE_AVTransportID</relatedStateVariable></argument><argument><name>ProtocolInfo</name><direction>out</direction><relatedStateVariable>A_ARG_TYPE_ProtocolInfo</relatedStateVariable></argument><argument><name>PeerConnectionManager</name><direction>out</direction><relatedStateVariable>A_ARG_TYPE_ConnectionManager</relatedStateVariable></argument><argument><name>PeerConnectionID</name><direction>out</direction><relatedStateVariable>A_ARG_TYPE_ConnectionID</relatedStateVariable></argument><argument><name>Direction</name><direction>out</direction><relatedStateVariable>A_ARG_TYPE_Direction</relatedStateVariable></argument><argument><name>Status</name><direction>out</direction><relatedStateVariable>A_ARG_TYPE_ConnectionStatus</relatedStateVariable></argument></argumentList></action>
</actionList>
<serviceStateTable>
<stateVariable sendEvents="yes"><name>SourceProtocolInfo</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="yes"><name>SinkProtocolInfo</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="yes"><name>CurrentConnectionIDs</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_ConnectionStatus</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_ConnectionManager</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_Direction</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_ProtocolInfo</name><dataType>string</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_ConnectionID</name><dataType>i4</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_AVTransportID</name><dataType>i4</dataType></stateVariable>
<stateVariable sendEvents="no"><name>A_ARG_TYPE_RcsID</name><dataType>i4</dataType></stateVariable>
</serviceStateTable>
</scpd>`
