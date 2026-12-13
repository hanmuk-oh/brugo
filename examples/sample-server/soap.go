package main

import (
	"encoding/xml"
	"net/http"
	"strings"
)

const (
	soap11 = "http://schemas.xmlsoap.org/soap/envelope/"
	soap12 = "http://www.w3.org/2003/05/soap-envelope"
)

type soapRequest struct {
	XMLName xml.Name `xml:"Envelope"`
	Body    struct {
		GetUser *struct {
			ID int `xml:"id"`
		} `xml:"GetUser"`
		CreateUser *struct {
			Name  string `xml:"name"`
			Email string `xml:"email"`
		} `xml:"CreateUser"`
		ListUsers *struct{} `xml:"ListUsers"`
	} `xml:"Body"`
}

type soapResponse struct {
	XMLName xml.Name `xml:"soap:Envelope"`
	NS      string   `xml:"xmlns:soap,attr"`
	Body    any      `xml:"soap:Body>content"`
}

type getUserResponse struct {
	XMLName xml.Name `xml:"GetUserResponse"`
	User    User     `xml:"user"`
}

type createUserResponse struct {
	XMLName xml.Name `xml:"CreateUserResponse"`
	User    User     `xml:"user"`
}

type listUsersResponse struct {
	XMLName xml.Name `xml:"ListUsersResponse"`
	Users   []User   `xml:"user"`
}

type soapFault struct {
	XMLName xml.Name `xml:"soap:Fault"`
	Code    string   `xml:"faultcode,omitempty"`
	String  string   `xml:"faultstring,omitempty"`
	Code12  string   `xml:"soap:Code>soap:Value,omitempty"`
	Text12  string   `xml:"soap:Reason>soap:Text,omitempty"`
}

// soapHandler answers GetUser, CreateUser and ListUsers in the SOAP version the client used.
func soapHandler(s *Store) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ns, contentType := soap11, "text/xml; charset=utf-8"
		if strings.HasPrefix(r.Header.Get("Content-Type"), "application/soap+xml") {
			ns, contentType = soap12, "application/soap+xml; charset=utf-8"
		}
		reply := func(code int, body any) {
			w.Header().Set("Content-Type", contentType)
			w.WriteHeader(code)
			w.Write([]byte(xml.Header))
			xml.NewEncoder(w).Encode(soapResponse{NS: ns, Body: body})
		}
		fault := func(msg string) {
			f := soapFault{Code: "soap:Client", String: msg}
			if ns == soap12 {
				f = soapFault{Code12: "soap:Sender", Text12: msg}
			}
			reply(http.StatusInternalServerError, f)
		}

		var req soapRequest
		if err := xml.NewDecoder(r.Body).Decode(&req); err != nil {
			fault("invalid SOAP envelope")
			return
		}
		switch {
		case req.Body.ListUsers != nil:
			reply(http.StatusOK, listUsersResponse{Users: s.List()})
			return
		case req.Body.CreateUser != nil:
			in := req.Body.CreateUser
			reply(http.StatusOK, createUserResponse{User: s.Create(User{Name: in.Name, Email: in.Email})})
			return
		case req.Body.GetUser == nil:
			fault("unknown operation")
			return
		}
		u, ok := s.Get(req.Body.GetUser.ID)
		if !ok {
			fault("user not found")
			return
		}
		reply(http.StatusOK, getUserResponse{User: u})
	})
}
