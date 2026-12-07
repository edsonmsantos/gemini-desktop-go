package license

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Receipt é o conteúdo assinado devolvido pelo servidor.
type Receipt struct {
	Licensed    bool   `json:"licensed"`
	Email       string `json:"email"`
	Plan        string `json:"plan"`
	ExpiresAt   string `json:"expiresAt"`
	ValidUntil  string `json:"validUntil"`
	DeviceID    string `json:"deviceId,omitempty"`
	MaxDevices  int    `json:"maxDevices,omitempty"`
	DevicesUsed int    `json:"devicesUsed,omitempty"`
	// Legacy marca recibos sem deviceId (emissão anterior ao controle de
	// dispositivos). Emitido apenas pela verificação local; nunca assinado.
	Legacy bool `json:"-"`
}

// ValidUntilTime interpreta o campo validUntil (RFC 3339 em UTC).
func (r Receipt) ValidUntilTime() time.Time {
	if r.ValidUntil == "" {
		return time.Time{}
	}
	ts, err := time.Parse(time.RFC3339, r.ValidUntil)
	if err != nil {
		return time.Time{}
	}
	return ts
}

// verifyReceipt valida a assinatura Ed25519 e devolve o conteúdo do recibo.
func (v *Verifier) verifyReceipt(payloadB64, signatureB64, expectedDeviceID string) (Receipt, error) {
	var receipt Receipt

	if strings.TrimSpace(payloadB64) == "" || strings.TrimSpace(signatureB64) == "" {
		return receipt, fmt.Errorf("recibo incompleto")
	}

	payload, err := decodeBase64URL(payloadB64)
	if err != nil {
		return receipt, fmt.Errorf("payload do recibo inválido: %w", err)
	}

	signature, err := base64.StdEncoding.DecodeString(signatureB64)
	if err != nil {
		return receipt, fmt.Errorf("assinatura do recibo inválida: %w", err)
	}

	pubkey, err := v.publicKey()
	if err != nil {
		return receipt, err
	}
	if len(pubkey) != ed25519.PublicKeySize {
		return receipt, fmt.Errorf("chave pública do recibo com tamanho inválido")
	}

	if !ed25519.Verify(ed25519.PublicKey(pubkey), payload, signature) {
		return receipt, fmt.Errorf("assinatura do recibo não confere")
	}

	if err := json.Unmarshal(payload, &receipt); err != nil {
		return receipt, fmt.Errorf("conteúdo do recibo inválido: %w", err)
	}

	if !receipt.Licensed {
		return receipt, fmt.Errorf("recibo não autoriza o uso")
	}

	// Compatibilidade de transição: recibos emitidos antes do controle de
	// dispositivos não trazem deviceId. Continuam válidos (a assinatura Ed25519
	// já foi verificada), mas o dispositivo é marcado como legado — o próximo
	// pedido de verificação reenvia o deviceId e o recibo passa a ser vinculado.
	// Quando o backend emitir sempre o campo, esta janela pode ser fechada.
	if strings.TrimSpace(receipt.DeviceID) == "" {
		receipt.Legacy = true
		return receipt, nil
	}
	if strings.TrimSpace(expectedDeviceID) == "" {
		return receipt, fmt.Errorf("identificador do dispositivo local ausente")
	}
	if receipt.DeviceID != expectedDeviceID {
		return receipt, fmt.Errorf("recibo emitido para outro dispositivo")
	}

	return receipt, nil
}

func decodeBase64URL(value string) ([]byte, error) {
	normalized := strings.NewReplacer("-", "+", "_", "/").Replace(value)
	if pad := len(normalized) % 4; pad != 0 {
		normalized += strings.Repeat("=", 4-pad)
	}
	return base64.StdEncoding.DecodeString(normalized)
}
