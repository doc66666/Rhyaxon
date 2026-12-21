package mesh

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"time"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

const (
	// Ephemeral certificates are valid for one day. They are only a transport
	// credential: the long-term Ed25519 identity key and pinned trust record do
	// not change when the certificate is renewed.
	certificateLifetime    = 24 * time.Hour
	certificateRenewBefore = 6 * time.Hour
	certificateBackdate    = time.Hour
	rpcProtocol            = "rhyaxon-mesh-rpc/v1"
)

// makeTLSCertificate creates an ephemeral self-signed certificate whose key is
// the node's Ed25519 identity key. It is not a CA credential: peers trust it
// only after the certificate public key exactly matches a locally pinned key.
func makeTLSCertificate(id *Identity, now time.Time) (tls.Certificate, error) {
	now = now.UTC()
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: id.Node, Organization: []string{"Rhyaxon mesh ephemeral"}},
		NotBefore:             now.Add(-certificateBackdate),
		NotAfter:              now.Add(certificateLifetime),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, id.PublicKey, id.PrivateKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: id.PrivateKey, Leaf: cert}, nil
}

func serverTLSConfig(cert tls.Certificate) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS13,
		MaxVersion:   tls.VersionTLS13,
		NextProtos:   []string{rpcProtocol, muxProtocol},
		// ClientAuth=RequireAnyClientCert requires proof of possession but
		// leaves trust to the explicit pinned-key lookup after the handshake.
		ClientAuth: tls.RequireAnyClientCert,
	}
}

func clientTLSConfig(cert tls.Certificate) *tls.Config {
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   tls.VersionTLS13,
		MaxVersion:   tls.VersionTLS13,
		NextProtos:   []string{rpcProtocol},
		// No Web PKI is involved. The handshake must prove possession of the
		// certificate key, then pinPeer checks that key against the trust store.
		InsecureSkipVerify: true,
	}
}

func muxClientTLSConfig(cert tls.Certificate) *tls.Config {
	return &tls.Config{
		Certificates:       []tls.Certificate{cert},
		MinVersion:         tls.VersionTLS13,
		MaxVersion:         tls.VersionTLS13,
		NextProtos:         []string{muxProtocol},
		InsecureSkipVerify: true,
	}
}

func peerPublicKey(state tls.ConnectionState, now time.Time) (ed25519.PublicKey, error) {
	if len(state.PeerCertificates) != 1 {
		return nil, fmt.Errorf("%w: missing peer certificate", c.ErrDenied)
	}
	cert := state.PeerCertificates[0]
	pub, ok := cert.PublicKey.(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: peer certificate is not Ed25519", c.ErrDenied)
	}
	if now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) || cert.IsCA {
		return nil, fmt.Errorf("%w: invalid peer certificate scope", c.ErrDenied)
	}
	return append(ed25519.PublicKey(nil), pub...), nil
}
