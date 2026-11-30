package crxsign

import (
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
)

// DefaultExtensionID é o ID fixo e estável global da extensão browser-bridge,
// derivado da chave pública RSA-2048 DefaultPublicKeyPEM.
const DefaultExtensionID = "jdmlnlfgfkhlpfemlbokahlichlbefkc"

// DefaultManifestKeyBase64 é a representação base64 da SPKI DER da chave pública,
// para inserção direta no campo "key" do manifest.json da extensão.
const DefaultManifestKeyBase64 = "MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAu3bUsidequlRZk7olR0n9z91hhVjJyu0CecTBGXunex9GXEJojeykDa98JXS64BCZZsyTleRGP/BG3jucUjo7xG89+x0qkL1xN0vE8HMYEx0rIwpzM0Uf1GEsEzWAMRaacV29DENSE+mm9pdNmhIBuVmv6DH9ej8RDGAVtClPNxTGv7JFopIFsKYxSRjv3bqIJMcBf8r89rwdV51sFSugD/dk18nI5Ce8yKuhHxsR/3CP7Oq7QNs3XLcR/jtd8niMModbZVlUAx3q18a3VhZdTmjRqmspM5LvwohNBVP0+fEuzxRXy1IR2eY70aTuJPS/nkhhOgfo2A1ZKt+ttr6iQIDAQAB"

// Comentário transparente de distribuição e segurança:
// Este par de chaves RSA-2048 está intencionalmente commitado de forma pública no repositório.
// A finalidade desta chave NÃO é autenticar segredos confidenciais, mas sim:
// 1) Garantir que a extensão Chromium possua um Extension ID ESTÁVEL e DETERMINÍSTICO
//    em qualquer máquina virgem, permitindo pareamento automático por Origin (chrome-extension://<id>);
// 2) Permitir a assinatura autônoma e empacotamento de arquivos CRX3 (formato de extensão do Chrome);
// 3) Habilitar políticas corporativas de instalação (ExtensionSettings) sem necessidade de devvault
//    ou ferramenta de compilação na máquina do usuário final.
// Este é o modelo padrão amplamente adotado em ferramentas open-source para automação e testes locais.

// DefaultPrivateKeyPEM contém a chave privada RSA-2048 padrão para assinatura de CRX3.
const DefaultPrivateKeyPEM = `-----BEGIN RSA PRIVATE KEY-----
MIIEowIBAAKCAQEAu3bUsidequlRZk7olR0n9z91hhVjJyu0CecTBGXunex9GXEJ
ojeykDa98JXS64BCZZsyTleRGP/BG3jucUjo7xG89+x0qkL1xN0vE8HMYEx0rIwp
zM0Uf1GEsEzWAMRaacV29DENSE+mm9pdNmhIBuVmv6DH9ej8RDGAVtClPNxTGv7J
FopIFsKYxSRjv3bqIJMcBf8r89rwdV51sFSugD/dk18nI5Ce8yKuhHxsR/3CP7Oq
7QNs3XLcR/jtd8niMModbZVlUAx3q18a3VhZdTmjRqmspM5LvwohNBVP0+fEuzxR
Xy1IR2eY70aTuJPS/nkhhOgfo2A1ZKt+ttr6iQIDAQABAoIBADt5vYySOhI+eQFd
CqR4fhwPCaHTOkSMtI+pvNpZ3qVDCQOf3d8WDbR8cbGZTzRBWo9y+DhrxtCoH+Ov
7/KIH8LtnUcJQZBdMy1UwWFizI1G5INz6rUb4aNtQQxQLFtM8KR7LjzWLTEieCkd
VBJ1blilwn4MrDRESXj3PZENnEcc0jGCF2tf+8r8+AYoVxBislIPOcICL/6iWPHF
6O2p0o/FoZmNntacw+I1if3JdlZh6M6oz4a77ZUtRwMh2pk+Z+mddxt06iplH6qw
xVynootTnz5vkDgaljWXAq5x3PviZRPlFT3Zq7DmKfQOMt6DT7dj1gZLVI1vwNzm
t2OqIGMCgYEA8Iz8adR8WXTqW/CELHBf1LuuarUq8oUWQeSrhGYsEbObVBr/nwUR
nosx3QXyFo6msSbK0wCQN44rfQ3BAkPsh+D2drmzfPajRhblyeL8UzAjcWbT+MK7
wX5fOypRYTTYboQ709vK6RqoOsWywELLAa2b1R2/VrqhggTR1Zvf64MCgYEAx4EF
yiPanPXEYMSj5QfE2SqKFwRohI0bea1O2tAftUMuekAJSu/xUd0Hr4b7HMnXax3Z
9kKaz/3qcZ9zT0SrsJt3xOfA0TeUa7nvL5UMk/h9qkSQDRBf5LBvNL52vGWn9Vuf
U9GqdwdYVeeIhj+EOVOHhVhQCz5fPbSZjcraaAMCgYAGFtuQ5kMblJ0WJLmD0nhq
jzG0G8/xgbL1ig9Zc6ir7gsBjwlngh5XEBj8Cll9frDzjRLXUo1UCrJJIR8Aqq2D
Jwu2J69Ge4vYi13XxXoztOVAyqSVCIDuPf+1JLYYqtjLu2c0Tr0NN5KIolaLDWXM
LhPiyjT8wg6yluKk8KQzdwKBgCdYdcjY61t7SOCAx4X600K1FgjWELrbjWig2mVj
GG3KMxdfG7YQvjoT6lkeuNWDpR12BK+BkUCl5h/Ef5xJgcbR0nwd7LQWTwoz4E01
Cwb/weDbpsE80nyqozP2wDoFnmtQR4rjVcglxbEjeZRoYG5h399XfGnLQkNMI+CH
+iz7AoGBAI/N+LNgij3snPo4BNFNUh37qafCT3TkUD32iqGGwLS8mcRrt809IA5k
Z1kNZmryOav9hQnqo5vZmWfWHIymNh1I4J3R8s1EnA6visqBu2g6GhlwojxfkEF8
PF3BjYnwX58wt/rNgd/G0O5LlH+0LF8KjbZCuzMCTSghj1QwqLKr
-----END RSA PRIVATE KEY-----`

// DefaultPublicKeyPEM contém a chave pública RSA-2048 padrão (SubjectPublicKeyInfo).
const DefaultPublicKeyPEM = `-----BEGIN PUBLIC KEY-----
MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAu3bUsidequlRZk7olR0n
9z91hhVjJyu0CecTBGXunex9GXEJojeykDa98JXS64BCZZsyTleRGP/BG3jucUjo
7xG89+x0qkL1xN0vE8HMYEx0rIwpzM0Uf1GEsEzWAMRaacV29DENSE+mm9pdNmhI
BuVmv6DH9ej8RDGAVtClPNxTGv7JFopIFsKYxSRjv3bqIJMcBf8r89rwdV51sFSu
gD/dk18nI5Ce8yKuhHxsR/3CP7Oq7QNs3XLcR/jtd8niMModbZVlUAx3q18a3VhZ
dTmjRqmspM5LvwohNBVP0+fEuzxRXy1IR2eY70aTuJPS/nkhhOgfo2A1ZKt+ttr6
iQIDAQAB
-----END PUBLIC KEY-----`

// ParsePrivateKey decodifica uma chave privada RSA PEM (PKCS#1 ou PKCS#8).
func ParsePrivateKey(pemStr string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, errors.New("falha ao decodificar bloco PEM da chave privada")
	}
	if priv, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return priv, nil
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("formato de chave privada não suportado: %w", err)
	}
	rsaPriv, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("chave não é do tipo RSA")
	}
	return rsaPriv, nil
}

// ParsePublicKey decodifica uma chave pública RSA PEM (PKIX / SubjectPublicKeyInfo).
func ParsePublicKey(pemStr string) (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, errors.New("falha ao decodificar bloco PEM da chave pública")
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("falha ao parsear chave pública PKIX: %w", err)
	}
	rsaPub, ok := pub.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("chave pública não é RSA")
	}
	return rsaPub, nil
}

// DefaultPrivateKey retorna a chave privada padrão RSA-2048 pré-configurada.
func DefaultPrivateKey() (*rsa.PrivateKey, error) {
	return ParsePrivateKey(DefaultPrivateKeyPEM)
}

// DefaultPublicKey retorna a chave pública padrão RSA-2048 pré-configurada.
func DefaultPublicKey() (*rsa.PublicKey, error) {
	return ParsePublicKey(DefaultPublicKeyPEM)
}

// PublicKeySPKIDER serializa uma chave pública RSA no formato SubjectPublicKeyInfo DER.
func PublicKeySPKIDER(pub *rsa.PublicKey) ([]byte, error) {
	return x509.MarshalPKIXPublicKey(pub)
}

// ExtensionIDFromSPKI calcula o ID de extensão de 32 caracteres (alfabeto a-p)
// a partir dos bytes DER do SubjectPublicKeyInfo.
// Algoritmo Chromium: SHA256(spki) -> primeiros 16 bytes -> cada byte convertido em dois
// caracteres mapeando o nibble alto e o nibble baixo para 'a' + nibble.
func ExtensionIDFromSPKI(spkiDER []byte) string {
	h := sha256.Sum256(spkiDER)
	var sb strings.Builder
	sb.Grow(32)
	for _, b := range h[:16] {
		hi := (b >> 4) & 0x0f
		lo := b & 0x0f
		sb.WriteByte(byte('a' + hi))
		sb.WriteByte(byte('a' + lo))
	}
	return sb.String()
}

// ExtensionIDFromPublicKey retorna o ID de extensão para uma chave pública específica.
func ExtensionIDFromPublicKey(pub *rsa.PublicKey) (string, error) {
	der, err := PublicKeySPKIDER(pub)
	if err != nil {
		return "", err
	}
	return ExtensionIDFromSPKI(der), nil
}

// ExtensionID retorna o ID determinístico padrão da extensão associada à chave commitada.
func ExtensionID() string {
	return DefaultExtensionID
}
