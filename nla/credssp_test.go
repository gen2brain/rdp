package nla

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"testing"
	"time"
)

func selfSigned(t *testing.T, key crypto.Signer) *x509.Certificate {
	t.Helper()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "server"},
		NotBefore:    time.Now(),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestPublicKeyBytes(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	got, err := publicKeyBytes(selfSigned(t, rsaKey))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, x509.MarshalPKCS1PublicKey(&rsaKey.PublicKey)) {
		t.Error("RSA key is not its PKCS#1 encoding")
	}

	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	got, err = publicKeyBytes(selfSigned(t, ecKey))
	if err != nil {
		t.Fatal(err)
	}
	ecdhKey, err := ecKey.PublicKey.ECDH()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, ecdhKey.Bytes()) {
		t.Error("ECDSA key is not its uncompressed point")
	}
}
