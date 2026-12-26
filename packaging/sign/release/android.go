package main

import (
	"bytes"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

// certificate makes the certificate of the Android app. Android updates an app
// only from a file with the very same certificate, so nothing in here may ever
// change. The signature of an RSA key is the same each time.
func certificate(armored string) (der, key []byte, err error) {
	k, err := private(armored)
	if err != nil {
		return nil, nil, err
	}
	name := pkix.Name{CommonName: "Network_Mesh"}
	c := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: name, Issuer: name, SignatureAlgorithm: x509.SHA256WithRSA,
		NotBefore: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), NotAfter: time.Date(2076, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	if der, err = x509.CreateCertificate(rand.Reader, c, c, k.Public(), k); err != nil {
		return nil, nil, err
	}
	key, err = x509.MarshalPKCS8PrivateKey(k)
	return der, key, err
}

func android(armored, dir string) error {
	cert, key, err := certificate(armored)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	pem.Encode(&b, &pem.Block{Type: "CERTIFICATE", Bytes: cert})
	if err := os.WriteFile(filepath.Join(dir, "cert.pem"), b.Bytes(), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "key.pk8"), key, 0o600)
}
