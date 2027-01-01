package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/peteraba/envmagic/internal"
)

const (
	reuseManifestVersion = 1
	// Shorter values can be guessed offline from their fingerprints.
	minReuseKeyBytes = 16
	exitReuseMatch   = 3
)

// reuseManifest holds no variable names, so it does not reveal what the trusted store contains.
type reuseManifest struct {
	Version      int       `json:"version"`
	Created      time.Time `json:"created"`
	Salt         []byte    `json:"salt"`
	Fingerprints [][]byte  `json:"fingerprints"`
}

func cmdReuseManifest(_ context.Context, cmd *cli.Command) error {
	if cmd.NArg() == 0 {
		return cli.Exit("usage: envmagic reuse-manifest [-n NS] NAME...", 2)
	}
	names, err := parseNames(cmd.Args().Slice())
	if err != nil {
		return err
	}

	m := reuseManifest{Version: reuseManifestVersion, Created: time.Now().UTC().Truncate(time.Second), Salt: make([]byte, sha256.Size)}
	if _, err := rand.Read(m.Salt); err != nil {
		return errorf("generate salt: %v", err)
	}
	failed, err := eachFingerprint(cmd.String("namespace"), names, m.Salt, func(_ string, sum []byte) {
		// A repeated fingerprint would reveal that two trusted names share a value.
		if !slices.ContainsFunc(m.Fingerprints, func(known []byte) bool { return hmac.Equal(known, sum) }) {
			m.Fingerprints = append(m.Fingerprints, sum)
		}
	})
	if err != nil {
		return err
	}
	if failed > 0 {
		return errorf("no manifest written: %d of %d selected value(s) unusable", failed, len(names))
	}

	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return errorf("encode manifest: %v", err)
	}
	if _, err := fmt.Println(string(data)); err != nil {
		return errorf("write stdout: %v", err)
	}
	return nil
}

func cmdReuseCheck(_ context.Context, cmd *cli.Command) error {
	if cmd.NArg() < 2 {
		return cli.Exit("usage: envmagic reuse-check [-n NS] MANIFEST NAME...", 2)
	}
	names, err := parseNames(cmd.Args().Tail())
	if err != nil {
		return err
	}
	m, err := readReuseManifest(cmd.Args().First())
	if err != nil {
		return err
	}

	matches := 0
	failed, err := eachFingerprint(cmd.String("namespace"), names, m.Salt, func(name string, sum []byte) {
		if slices.ContainsFunc(m.Fingerprints, func(known []byte) bool { return hmac.Equal(known, sum) }) {
			matches++
			if _, err := fmt.Println(name); err != nil {
				fmt.Fprintf(os.Stderr, "envmagic: cannot print matching name %s: %v\n", name, err)
			}
		}
	})
	if err != nil {
		return err
	}
	created := m.Created.Format(time.RFC3339)
	// A proven match outranks an incomplete check: the reuse is certain either way.
	if matches > 0 {
		return cli.Exit(fmt.Sprintf("envmagic: %d of %d selected value(s) match the manifest created %s", matches, len(names), created), exitReuseMatch)
	}
	if failed > 0 {
		return errorf("incomplete check: %d of %d selected value(s) unusable", failed, len(names))
	}
	fmt.Fprintf(os.Stderr, "envmagic: no match for %d selected value(s) in the manifest created %s\n", len(names), created)
	return nil
}

func readReuseManifest(path string) (reuseManifest, error) {
	var m reuseManifest
	data, err := os.ReadFile(path)
	if err != nil {
		return m, errorf("read manifest: %v", err)
	}
	// Decoder errors can quote input, and a wrong path may point at plaintext secrets.
	invalid := errorf("%s is not a valid reuse manifest", path)
	var header struct {
		Version int `json:"version"`
	}
	if json.Unmarshal(data, &header) != nil || header.Version < 1 {
		return m, invalid
	}
	if header.Version != reuseManifestVersion {
		return m, errorf("unsupported reuse manifest version %d (expected %d)", header.Version, reuseManifestVersion)
	}
	if json.Unmarshal(data, &m) != nil || m.Created.IsZero() || len(m.Salt) != sha256.Size || len(m.Fingerprints) == 0 ||
		slices.ContainsFunc(m.Fingerprints, func(sum []byte) bool { return len(sum) != sha256.Size }) {
		return m, invalid
	}
	return m, nil
}

// eachFingerprint calls use with the salted fingerprint of every usable value.
// It reports the unusable ones on stderr and returns their count.
func eachFingerprint(namespace string, names []string, salt []byte, use func(name string, sum []byte)) (int, error) {
	s, key, _, err := openActiveStore(true)
	if err != nil {
		return 0, err
	}
	defer func() { _ = s.Close() }()

	failed := 0
	for _, name := range names {
		enc, err := s.Get(namespace, name)
		var plain []byte
		if err == nil {
			plain, err = internal.Decrypt(key, enc, internal.AD(namespace, name))
		}
		switch {
		case errors.Is(err, internal.ErrEntryNotFound):
			fmt.Fprintf(os.Stderr, "envmagic: %s not found in namespace %q\n", name, namespace)
		case err != nil:
			fmt.Fprintf(os.Stderr, "envmagic: cannot read %s: %v\n", name, err)
		case len(plain) < minReuseKeyBytes:
			fmt.Fprintf(os.Stderr, "envmagic: %s is shorter than %d bytes; select only high-entropy API keys\n", name, minReuseKeyBytes)
		default:
			mac := hmac.New(sha256.New, salt)
			mac.Write(plain)
			use(name, mac.Sum(nil))
			continue
		}
		failed++
	}
	return failed, nil
}
