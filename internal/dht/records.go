// Copyright (C) 2026 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package dht

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"buf.build/go/protovalidate"
	"github.com/syncthing/syncthing/internal/cipher"
	"github.com/syncthing/syncthing/internal/gen/discoproto"
	"github.com/syncthing/syncthing/lib/protocol"
	"golang.org/x/crypto/chacha20poly1305"
	"google.golang.org/protobuf/proto"
)

const (
	MaxRecordLifetime    = 2 * time.Hour
	timeValueGranularity = 8 * time.Hour

	dhtSignatureDomain = "syncthing-dht-discovery-v1\x00"
	dhtRecordKeySeed   = "syncthing-dht-record-key-v1\x00"
	dhtRecordNamespace = "device"
)

// discoveryTimeValue staggers rotation across devices.
func discoveryTimeValue(id protocol.DeviceID, now time.Time) uint64 {
	return (uint64(now.Unix()) + binary.BigEndian.Uint64(id[:8])) / uint64(timeValueGranularity.Seconds()) //nolint:gosec // intentionally wraps
}

// recordSigningKey generates the record signing key, which also decides the
// record lookup key. If keyEnc is nil the key is based only on public data (device
// ID + time value); if keyEnc is set, it is used for generating the seed and
// hence signing key.
func recordSigningKey(id protocol.DeviceID, timeValue uint64, keyEnc cipher.Sealer) ed25519.PrivateKey {
	input := append([]byte(dhtRecordKeySeed), id[:]...)
	seed := sha256.Sum256(binary.BigEndian.AppendUint64(input, timeValue))
	if keyEnc != nil {
		seed = sha256.Sum256(keyEnc.Seal(seed[:]))
	}
	return ed25519.NewKeyFromSeed(seed[:])
}

// recordIDForDevice is the string ID used for lookups for the given device ID etc
func recordIDForDevice(id protocol.DeviceID, timeValue uint64, keyEnc cipher.Sealer) string {
	key := recordSigningKey(id, timeValue, keyEnc)
	return recordIDForSigner(key, keyEnc != nil)
}

func recordPrefix(encrypted bool) string {
	if encrypted {
		return "/" + dhtRecordNamespace + "/enc/"
	}
	return "/" + dhtRecordNamespace + "/pub/"
}

func recordIDForSigner(key ed25519.PrivateKey, encrypted bool) string {
	keyStr := base64.RawURLEncoding.EncodeToString(key.Public().(ed25519.PublicKey)) //nolint:forcetypeassert
	return recordPrefix(encrypted) + keyStr
}

// recordMessage includes the wire payload (possibly ciphertext), version,
// expiry and device signature, in a deterministic format for signing.
func recordMessage(record *discoproto.DHTRecord) ([]byte, error) {
	unsigned := proto.CloneOf(record)
	unsigned.RecordSignature = nil
	return proto.MarshalOptions{Deterministic: true}.Marshal(unsigned)
}

// discoveryTimeValues includes the previous period while an announcement
// from that period can still be valid.
func discoveryTimeValues(id protocol.DeviceID, now time.Time) []uint64 {
	current := discoveryTimeValue(id, now)
	oldest := discoveryTimeValue(id, now.Add(-MaxRecordLifetime))
	if oldest != current {
		return []uint64{current, oldest}
	}
	return []uint64{current}
}

// encodeRecord returns a signed DHTRecord containing the payload
func encodeRecord(payload *discoproto.DHTPayload, certSigner crypto.Signer, recordSigner ed25519.PrivateKey, recEnc cipher.Sealer) ([]byte, error) {
	if err := protovalidate.Validate(payload); err != nil {
		return nil, err
	}
	bs, err := proto.Marshal(payload)
	if err != nil {
		return nil, err
	}
	signature, err := signPayload(certSigner, bs)
	if err != nil {
		return nil, err
	}
	record := &discoproto.DHTRecord{
		Version:          discoproto.DHTRecordVersion_DHT_RECORD_VERSION_PLAINTEXT,
		ExpiresUnix:      payload.ExpiresUnix,
		Payload:          bs,
		PayloadSignature: signature,
	}

	if recEnc != nil {
		record.Payload = recEnc.Seal(record.Payload)
		record.Version = discoproto.DHTRecordVersion_DHT_RECORD_VERSION_ENCRYPTED
	}

	message, err := recordMessage(record)
	if err != nil {
		return nil, err
	}
	record.RecordSignature = ed25519.Sign(recordSigner, message)

	if err := protovalidate.Validate(record); err != nil {
		return nil, err
	}

	return proto.Marshal(record)
}

// validateRecord verifies the signed record and binds it to its DHT key.
func validateRecord(key string, value []byte, now time.Time, recEnc, keyEnc cipher.Sealer) (*discoproto.DHTRecord, *discoproto.DHTPayload, error) {
	if len(value) > 8192 {
		return nil, nil, errors.New("invalid discovery record size")
	}

	// We can unmarshal the record
	var record discoproto.DHTRecord
	if err := proto.Unmarshal(value, &record); err != nil {
		return nil, nil, err
	}
	if err := protovalidate.Validate(&record); err != nil {
		return nil, nil, err
	}

	// It should not have expired. We also check the expiry is not in the
	// far future, while keeping some leeway for increasing the expiry time
	// in the future.
	if record.ExpiresUnix > math.MaxInt64 {
		return nil, nil, errors.New("invalid discovery expiration")
	}
	expires := time.Unix(int64(record.ExpiresUnix), 0)
	if now.After(expires) || expires.After(now.Add(4*MaxRecordLifetime)) {
		return nil, nil, errors.New("invalid discovery expiration")
	}

	encrypted := record.Version == discoproto.DHTRecordVersion_DHT_RECORD_VERSION_ENCRYPTED
	encoded, ok := strings.CutPrefix(key, recordPrefix(encrypted))
	if !ok || len(encoded) != base64.RawURLEncoding.EncodedLen(ed25519.PublicKeySize) {
		return nil, nil, errors.New("invalid discovery lookup key")
	}
	public, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || len(public) != ed25519.PublicKeySize {
		return nil, nil, errors.New("invalid discovery public key")
	}
	message, err := recordMessage(&record)
	if err != nil {
		return nil, nil, err
	}
	if !ed25519.Verify(public, message, record.RecordSignature) {
		return nil, nil, errors.New("invalid discovery record signature")
	}

	bs := record.Payload
	switch record.Version {
	case discoproto.DHTRecordVersion_DHT_RECORD_VERSION_ENCRYPTED:
		if len(bs) < chacha20poly1305.NonceSizeX+chacha20poly1305.Overhead {
			return nil, nil, errors.New("impossibly short encrypted record")
		}
		if recEnc == nil {
			// no further checks can be done
			return &record, nil, nil
		}
		bs, err = recEnc.Open(bs)
		if err != nil {
			return nil, nil, err
		}
	case discoproto.DHTRecordVersion_DHT_RECORD_VERSION_PLAINTEXT:
		// The payload is already plaintext.
	default:
		return nil, nil, fmt.Errorf("unknown record version %v", record.Version)
	}

	// We can unmarshal the message inside
	var payload discoproto.DHTPayload
	if err := proto.Unmarshal(bs, &payload); err != nil {
		return nil, nil, err
	}
	if err := protovalidate.Validate(&payload); err != nil {
		return nil, nil, err
	}

	// The record expires value should match the signed expires value
	if record.ExpiresUnix != payload.ExpiresUnix {
		return nil, nil, errors.New("sequence mismatch")
	}

	// The lookup key should match the device ID in the record
	id := protocol.NewDeviceID(payload.Certificate)
	if key != recordIDForDevice(id, payload.TimeValue, keyEnc) {
		return nil, nil, errors.New("incorrect discovery record key")
	}

	// We can parse the certificate inside the message
	cert, err := x509.ParseCertificate(payload.Certificate)
	if err != nil {
		return nil, nil, fmt.Errorf("bad certificate: %w", err)
	}
	// ... and verify that it signed the record
	if err := checkSignature(cert, bs, record.PayloadSignature); err != nil {
		return nil, nil, fmt.Errorf("invalid discovery signature: %w", err)
	}

	return &record, &payload, nil
}

// checkSignature verifies that the payload in the record was signed by the certificate
func checkSignature(cert *x509.Certificate, payload, signature []byte) error {
	algorithm, err := dhtSignatureAlgorithm(cert.PublicKey)
	if err != nil {
		return err
	}
	if err := cert.CheckSignature(algorithm, append([]byte(dhtSignatureDomain), payload...), signature); err != nil {
		return fmt.Errorf("invalid discovery signature: %w", err)
	}
	return nil
}

// signPayload creates the signature for the payload, in the format expected by checkSignature
func signPayload(key crypto.Signer, payload []byte) ([]byte, error) {
	algorithm, err := dhtSignatureAlgorithm(key.Public())
	if err != nil {
		return nil, err
	}
	message := append([]byte(dhtSignatureDomain), payload...)
	var opts crypto.SignerOpts = crypto.Hash(0)
	if algorithm != x509.PureEd25519 {
		digest := sha256.Sum256(message)
		message = digest[:]
		opts = crypto.SHA256
	}
	if algorithm == x509.SHA256WithRSAPSS {
		opts = &rsa.PSSOptions{SaltLength: rsa.PSSSaltLengthEqualsHash, Hash: crypto.SHA256}
	}
	return key.Sign(rand.Reader, message, opts)
}

func dhtSignatureAlgorithm(public crypto.PublicKey) (x509.SignatureAlgorithm, error) {
	switch public.(type) {
	case ed25519.PublicKey:
		return x509.PureEd25519, nil
	case *ecdsa.PublicKey:
		return x509.ECDSAWithSHA256, nil
	case *rsa.PublicKey:
		return x509.SHA256WithRSAPSS, nil
	default:
		return x509.UnknownSignatureAlgorithm, fmt.Errorf("unsupported discovery public key type %T", public)
	}
}

// dhtRecordValidator is used by libp2p to validate records when receiving
// them from the network
type dhtRecordValidator struct{}

func (dhtRecordValidator) Validate(key string, value []byte) error {
	_, _, err := validateRecord(key, value, time.Now(), nil, nil)
	if err != nil {
		slog.Info("Rejecting DHT record in validate", "key", key, "error", err)
	}
	return err
}

// Select returns the index of the newest valid record.
func (dhtRecordValidator) Select(key string, values [][]byte) (int, error) {
	idx := -1
	var best uint64
	now := time.Now()
	for i, value := range values {
		record, _, err := validateRecord(key, value, now, nil, nil)
		if err != nil {
			slog.Info("Rejecting DHT record in select", "key", key, "error", err)
		}
		if err == nil && (idx == -1 || record.ExpiresUnix > best) {
			idx, best = i, record.ExpiresUnix
		}
	}
	if idx == -1 {
		return 0, errors.New("no valid discovery records")
	}
	return idx, nil
}
