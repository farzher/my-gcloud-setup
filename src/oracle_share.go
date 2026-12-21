package main

import (
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Keep only public information in the UI. The same label resumes an unfinished exchange.
type oracleShare struct {
	path, public, fingerprint string
	user, tenancy, region     string
}

func newOracleShare(profile string) (oracleShare, error) {
	dir := filepath.Dir(oracleConfigPath())
	if err := os.MkdirAll(dir, 0700); err != nil {
		return oracleShare{}, err
	}
	path := filepath.Join(dir, profile+".pem")
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			return oracleShare{}, err
		}
		data = pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
		data = append(data, "OCI_API_KEY\n"...)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return oracleShare{}, err
		}
		_, err = f.Write(data)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			os.Remove(path)
			return oracleShare{}, err
		}
	} else if err != nil {
		return oracleShare{}, err
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "RSA PRIVATE KEY" {
		return oracleShare{}, errors.New("Invalid local Oracle key file.")
	}
	key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
	if err != nil {
		return oracleShare{}, err
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return oracleShare{}, err
	}
	public := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	// OCI identifies API signing keys by the colon-separated MD5 of the public DER.
	return oracleShare{path: path, public: string(public), fingerprint: strings.ReplaceAll(fmt.Sprintf("% x", md5.Sum(der)), " ", ":")}, nil
}

var oracleUserID = regexp.MustCompile(`^ocid1\.user\.oc1\.\.[a-z0-9]+$`)

// Never install a pasted profile verbatim, especially its key_file or other CLI options.
func (s *oracleShare) parse(snippet string) error {
	s.user, s.tenancy, s.region = "", "", ""
	fields := map[string]string{}
	for _, line := range strings.Split(snippet, "\n") {
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		switch name {
		case "user", "tenancy", "region", "fingerprint":
			if _, seen := fields[name]; seen {
				return errors.New("Paste a single OCI configuration preview.")
			}
			fields[name] = strings.TrimSpace(value)
		}
	}
	if !oracleUserID.MatchString(fields["user"]) || !tenancyID.MatchString(fields["tenancy"]) || !slices.Contains(oracleRegions, fields["region"]) {
		return errors.New("Paste the OCI configuration preview with user, tenancy, region and fingerprint.")
	}
	if !strings.EqualFold(fields["fingerprint"], s.fingerprint) {
		return errors.New("Fingerprint mismatch. Ask for the preview of this exact public key.")
	}
	s.user, s.tenancy, s.region = fields["user"], fields["tenancy"], fields["region"]
	return nil
}

func (s oracleShare) connect(profile string) error {
	section := fmt.Sprintf("\n[%s]\nuser=%s\nfingerprint=%s\ntenancy=%s\nregion=%s\nkey_file=%s\n", profile, s.user, s.fingerprint, s.tenancy, s.region, s.path)
	// Verify the key and tenancy before changing the user's OCI config.
	path := oracleConfigPath()
	tmp, err := os.CreateTemp(filepath.Dir(path), ".verify-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(section)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	client := oracleClient{profile: profile, tenancy: s.tenancy, configFile: tmp.Name(), run: runTimeout}
	if session := client.session(); session.problem != "" {
		return errors.New(session.problem)
	}
	accounts, err := readOracleAccounts()
	if err != nil {
		return err
	}
	for _, a := range accounts {
		if a.profile == profile {
			return errors.New("That account label is already in use.")
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(section)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	return err
}
