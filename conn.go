package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"time"
)

// Wire protocol
//
// The connection is TLS 1.3. The server's certificate is throwaway and is not
// checked; instead both sides prove they know the shared secret with an HMAC
// over the TLS session's exported keying material (RFC 8446 §7.5). That value
// differs on every TLS session, so a man in the middle, who has to run two
// separate sessions, cannot relay a proof from one to the other.
//
//	client → server: protoMagic, HMAC(secret, "client" 0x00 ekm)
//	server → client: HMAC(secret, "server" 0x00 ekm)
//
// The client proves itself first, so a stranger who connects to the server
// learns nothing. After that, both sides exchange frames:
//
//	type (1 byte) | length (4 bytes, big endian) | payload
//
// A clip frame's payload is: text length (4) | text | image length (4) | image.

const (
	protoMagic = "CLIPSYNC/1\n"
	ekmLabel   = "EXPORTER-clipsync-auth-v1"

	frameClip byte = 1
	framePing byte = 2

	handshakeTimeout = 15 * time.Second
	idleTimeout      = 90 * time.Second // no frame at all for this long: peer is gone
	pingInterval     = 30 * time.Second
	transferTimeout  = 5 * time.Minute // to move one large image on a slow link
)

var errAuth = errors.New("authentication failed: the two sides do not have the same secret")

func proof(secret []byte, role string, ekm []byte) []byte {
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(role))
	m.Write([]byte{0})
	m.Write(ekm)
	return m.Sum(nil)
}

func channelBinding(c *tls.Conn) ([]byte, error) {
	st := c.ConnectionState()
	return st.ExportKeyingMaterial(ekmLabel, nil, 32)
}

func serverTLSConfig() (*tls.Config, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "clipsync"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
	}, nil
}

func clientTLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		// The certificate is throwaway; the server is authenticated by the
		// secret-based proof bound to this session (see above).
		InsecureSkipVerify: true,
	}
}

func authServer(c *tls.Conn, secret []byte) error {
	c.SetDeadline(time.Now().Add(handshakeTimeout))
	defer c.SetDeadline(time.Time{})
	if err := c.Handshake(); err != nil {
		return err
	}
	ekm, err := channelBinding(c)
	if err != nil {
		return err
	}
	buf := make([]byte, len(protoMagic)+sha256.Size)
	if _, err := io.ReadFull(c, buf); err != nil {
		return err
	}
	if string(buf[:len(protoMagic)]) != protoMagic {
		return errors.New("not a clipsync client")
	}
	if !hmac.Equal(buf[len(protoMagic):], proof(secret, "client", ekm)) {
		return errAuth
	}
	_, err = c.Write(proof(secret, "server", ekm))
	return err
}

func authClient(c *tls.Conn, secret []byte) error {
	c.SetDeadline(time.Now().Add(handshakeTimeout))
	defer c.SetDeadline(time.Time{})
	if err := c.Handshake(); err != nil {
		return err
	}
	ekm, err := channelBinding(c)
	if err != nil {
		return err
	}
	if _, err := c.Write(append([]byte(protoMagic), proof(secret, "client", ekm)...)); err != nil {
		return err
	}
	got := make([]byte, sha256.Size)
	if _, err := io.ReadFull(c, got); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return errAuth // the server hangs up on a wrong secret
		}
		return err
	}
	if !hmac.Equal(got, proof(secret, "server", ekm)) {
		return errAuth
	}
	return nil
}

func writeFrame(w io.Writer, typ byte, payload []byte) error {
	var hdr [5]byte
	hdr[0] = typ
	binary.BigEndian.PutUint32(hdr[1:], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	_, err := w.Write(payload)
	return err
}

func readFrameHeader(r io.Reader, max int) (typ byte, n int, err error) {
	var hdr [5]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, 0, err
	}
	size := binary.BigEndian.Uint32(hdr[1:])
	if uint64(size) > uint64(max) {
		return 0, 0, fmt.Errorf("peer sent %s, over the %s limit", humanSize(int64(size)), humanSize(int64(max)))
	}
	return hdr[0], int(size), nil
}

func encodeSnapshot(s Snapshot) []byte {
	b := make([]byte, 0, 8+s.Size())
	b = binary.BigEndian.AppendUint32(b, uint32(len(s.Text)))
	b = append(b, s.Text...)
	b = binary.BigEndian.AppendUint32(b, uint32(len(s.Image)))
	b = append(b, s.Image...)
	return b
}

func decodeSnapshot(b []byte) (Snapshot, error) {
	var s Snapshot
	var ok bool
	if s.Text, b, ok = cutChunk(b); !ok {
		return Snapshot{}, errors.New("malformed clip frame")
	}
	if s.Image, b, ok = cutChunk(b); !ok || len(b) != 0 {
		return Snapshot{}, errors.New("malformed clip frame")
	}
	return s, nil
}

func cutChunk(b []byte) (chunk, rest []byte, ok bool) {
	if len(b) < 4 {
		return nil, nil, false
	}
	n := binary.BigEndian.Uint32(b)
	b = b[4:]
	if uint64(n) > uint64(len(b)) {
		return nil, nil, false
	}
	if n == 0 {
		return nil, b, true
	}
	return b[:n], b[n:], true
}
