// Comm Head's own certificate, which it serves HTTPS with: made on its
// first start, kept beside its settings, and known to the Console by its
// fingerprint.

package commhead

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net"
	"os"
	"time"
)

// certYears is how long Comm Head's certificate holds. The Console trusts
// it by its fingerprint, not by who signed it or when it ends, so a long
// life only spares a computer a new one to tell the Console of.
const certYears = 20

// Fingerprint is the fingerprint of Comm Head's certificate, kept in
// certFile with its key in keyFile, made first when there is none: the
// SHA-256 of the certificate as it is sent, in lower-case hex, 64 digits.
// The person gives it to the Console, which checks it on every call.
func Fingerprint(certFile, keyFile string) (string, error) {
	_, fp, err := certificate(certFile, keyFile)
	return fp, err
}

// certificate is Comm Head's certificate and its fingerprint, from
// certFile and keyFile; when neither file is there, it first makes an
// ECDSA P-256 key and a certificate it signs itself, and keeps them. One
// file without the other, or two that do not go together, is an error:
// a new certificate would change the fingerprint the Console checks, so it
// is made only when a person removes both.
func certificate(certFile, keyFile string) (tls.Certificate, string, error) {
	_, certErr := os.Stat(certFile)
	_, keyErr := os.Stat(keyFile)
	if errors.Is(certErr, fs.ErrNotExist) && errors.Is(keyErr, fs.ErrNotExist) {
		if err := makeCertificate(certFile, keyFile); err != nil {
			return tls.Certificate{}, "", fmt.Errorf("make a certificate for Comm Head: %w", err)
		}
	}
	c, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("the certificate in %s and its key in %s cannot be used: %w; remove both to make a new one, then give the Console its new fingerprint", certFile, keyFile, err)
	}
	sum := sha256.Sum256(c.Certificate[0])
	return c, hex.EncodeToString(sum[:]), nil
}

// makeCertificate makes a key and a certificate it signs for Comm Head,
// for this computer's own names, and keeps them in certFile and keyFile.
func makeCertificate(certFile, keyFile string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "Comm Head"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(certYears, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
	}
	if host, err := os.Hostname(); err == nil && host != "localhost" {
		template.DNSNames = append(template.DNSNames, host)
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return err
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	// The key first: a certificate kept without it would be refused at
	// the next start rather than quietly made anew.
	if err := keepFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})); err != nil {
		return err
	}
	return keepFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}
