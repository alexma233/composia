package secret

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"strings"

	"filippo.io/age"
	"filippo.io/age/armor"
	"forgejo.alexma.top/alexma233/composia/internal/core/config"
)

func DecryptFile(filePath string, cfg *config.ControllerSecretsConfig) (string, error) {
	content, err := os.ReadFile(filePath) //nolint:gosec
	if err != nil {
		return "", fmt.Errorf("read encrypted secret file %q: %w", filePath, err)
	}
	return Decrypt(content, cfg)
}

func Decrypt(content []byte, cfg *config.ControllerSecretsConfig) (string, error) {
	_, decrypt, err := OpenDecryptor(cfg)
	if err != nil {
		return "", err
	}
	return decrypt(content)
}

// OpenDecryptor binds a render to one identity file read, even if the file rotates mid-request.
func OpenDecryptor(cfg *config.ControllerSecretsConfig) ([32]byte, func([]byte) (string, error), error) {
	identities, digest, err := loadIdentities(cfg.IdentityFile)
	if err != nil {
		return [32]byte{}, nil, err
	}
	return digest, func(content []byte) (string, error) {
		return decryptWithIdentities(content, identities)
	}, nil
}

func decryptWithIdentities(content []byte, identities []age.Identity) (string, error) {
	reader, err := openAgeReader(content)
	if err != nil {
		return "", err
	}
	decrypted, err := age.Decrypt(reader, identities...)
	if err != nil {
		return "", fmt.Errorf("decrypt secret payload: %w", err)
	}
	plaintext, err := io.ReadAll(decrypted)
	if err != nil {
		return "", fmt.Errorf("read decrypted secret payload: %w", err)
	}
	return string(plaintext), nil
}

func Encrypt(content string, cfg *config.ControllerSecretsConfig) ([]byte, error) {
	recipients, err := loadEncryptionRecipients(cfg)
	if err != nil {
		return nil, err
	}
	buffer := bytes.Buffer{}
	writer := io.Writer(&buffer)
	var armorWriter io.WriteCloser
	if cfg.Armor == nil || *cfg.Armor {
		armorWriter = armor.NewWriter(&buffer)
		writer = armorWriter
	}
	encryptedWriter, err := age.Encrypt(writer, recipients...)
	if err != nil {
		if armorWriter != nil {
			_ = armorWriter.Close()
		}
		return nil, fmt.Errorf("create age encrypt writer: %w", err)
	}
	if _, err := io.WriteString(encryptedWriter, content); err != nil {
		_ = encryptedWriter.Close()
		if armorWriter != nil {
			_ = armorWriter.Close()
		}
		return nil, fmt.Errorf("write encrypted secret payload: %w", err)
	}
	if err := encryptedWriter.Close(); err != nil {
		if armorWriter != nil {
			_ = armorWriter.Close()
		}
		return nil, fmt.Errorf("close age encrypt writer: %w", err)
	}
	if armorWriter != nil {
		if err := armorWriter.Close(); err != nil {
			return nil, fmt.Errorf("close age armor writer: %w", err)
		}
	}
	return buffer.Bytes(), nil
}

func loadEncryptionRecipients(cfg *config.ControllerSecretsConfig) ([]age.Recipient, error) {
	if strings.TrimSpace(cfg.RecipientFile) != "" {
		return loadRecipients(cfg.RecipientFile)
	}

	identities, _, err := loadIdentities(cfg.IdentityFile)
	if err != nil {
		return nil, err
	}
	recipients := make([]age.Recipient, 0, len(identities))
	for _, identity := range identities {
		switch id := identity.(type) {
		case *age.HybridIdentity:
			recipients = append(recipients, id.Recipient())
		case *age.X25519Identity:
			recipients = append(recipients, id.Recipient())
		default:
			return nil, fmt.Errorf("derive age recipient from %q: unsupported identity type %T", cfg.IdentityFile, identity)
		}
	}
	if len(recipients) == 0 {
		return nil, fmt.Errorf("age identity file %q did not contain any identities", cfg.IdentityFile)
	}
	return recipients, nil
}

func openAgeReader(content []byte) (io.Reader, error) {
	trimmed := bytes.TrimSpace(content)
	if bytes.HasPrefix(trimmed, []byte("-----BEGIN AGE ENCRYPTED FILE-----")) {
		return armor.NewReader(bytes.NewReader(content)), nil
	}
	return bytes.NewReader(content), nil
}

func loadIdentities(filePath string) ([]age.Identity, [32]byte, error) {
	content, err := os.ReadFile(filePath) //nolint:gosec
	if err != nil {
		return nil, [32]byte{}, fmt.Errorf("read age identity file %q: %w", filePath, err)
	}
	identities, err := age.ParseIdentities(bytes.NewReader(content))
	if err != nil {
		return nil, [32]byte{}, fmt.Errorf("parse age identities from %q: %w", filePath, err)
	}
	return identities, sha256.Sum256(content), nil
}

func loadRecipients(filePath string) ([]age.Recipient, error) {
	content, err := os.ReadFile(filePath) //nolint:gosec
	if err != nil {
		return nil, fmt.Errorf("read age recipient file %q: %w", filePath, err)
	}
	lines := strings.Split(string(content), "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	recipients, err := age.ParseRecipients(strings.NewReader(strings.Join(lines, "\n"))) //nolint:staticcheck // Existing installations use X25519 recipients as well as hybrid recipients.
	if err != nil {
		return nil, fmt.Errorf("parse age recipients from %q: %w", filePath, err)
	}
	return recipients, nil
}
