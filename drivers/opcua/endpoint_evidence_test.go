package opcua

import (
	"context"
	"fmt"
	"net"
	"testing"

	"github.com/gopcua/opcua/ua"
)

func TestOneShotEndpointEvidenceReportsConnectionRefusalNotInvalidSource(t *testing.T) {
	ln, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	o := Options{Endpoint: fmt.Sprintf("opc.tcp://127.0.0.1:%d", port), TimeoutMS: 250, AllowInsecure: true}
	var data []EndpointEvidence
	observe := func(e EndpointEvidence) { data = append(data, e) }
	if _, err := ReadWithEndpointEvidence(context.Background(), o, nil, Source{}, observe); err == nil || len(data) != 0 {
		t.Fatalf("invalid source treated as exchange: %v %v", data, err)
	}
	if _, err := ReadWithEndpointEvidence(context.Background(), o, nil, Source{NamespaceURI: "urn:monitor", Identifier: "s=point"}, observe); err == nil || len(data) != 1 || data[0] != EndpointUnavailable {
		t.Fatalf("refused connection evidence: %v %v", data, err)
	}
}

func TestEndpointEvidenceDoesNotPromoteDataOrAuthorizationErrors(t *testing.T) {
	for _, err := range []error{ua.StatusBadNoCommunication, ua.StatusBadNodeIDUnknown, ua.StatusBadUserAccessDenied, ua.StatusBadIdentityTokenRejected} {
		reportEndpointFailure(context.Background(), func(e EndpointEvidence) { t.Fatalf("%v yielded a transport verdict %v", err, e) }, err)
	}
}
