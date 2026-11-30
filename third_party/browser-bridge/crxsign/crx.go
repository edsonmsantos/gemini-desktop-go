package crxsign

import (
	"archive/zip"
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Magic CRX3 ("Cr24")
var crx3Magic = []byte{'C', 'r', '2', '4'}

// Protobuf helper functions (sem dependências externas)
func encodeVarint(val uint64) []byte {
	buf := make([]byte, binary.MaxVarintLen64)
	n := binary.PutUvarint(buf, val)
	return buf[:n]
}

func encodeTag(fieldNum uint64, wireType uint64) []byte {
	return encodeVarint((fieldNum << 3) | wireType)
}

func encodeBytesField(fieldNum uint64, data []byte) []byte {
	tag := encodeTag(fieldNum, 2) // wire type 2 = length-delimited
	length := encodeVarint(uint64(len(data)))
	res := make([]byte, 0, len(tag)+len(length)+len(data))
	res = append(res, tag...)
	res = append(res, length...)
	res = append(res, data...)
	return res
}

func encodeVarintField(fieldNum uint64, val uint64) []byte {
	tag := encodeTag(fieldNum, 0) // wire type 0 = varint
	v := encodeVarint(val)
	res := make([]byte, 0, len(tag)+len(v))
	res = append(res, tag...)
	res = append(res, v...)
	return res
}

type protoField struct {
	fieldNum uint64
	wireType uint64
	data     []byte
	val      uint64
}

func decodeProtoFields(b []byte) ([]protoField, error) {
	var fields []protoField
	r := bytes.NewReader(b)
	for r.Len() > 0 {
		tag, err := binary.ReadUvarint(r)
		if err != nil {
			return nil, err
		}
		fieldNum := tag >> 3
		wireType := tag & 0x07

		switch wireType {
		case 0: // varint
			v, err := binary.ReadUvarint(r)
			if err != nil {
				return nil, err
			}
			fields = append(fields, protoField{fieldNum: fieldNum, wireType: wireType, val: v})
		case 2: // length-delimited
			length, err := binary.ReadUvarint(r)
			if err != nil {
				return nil, err
			}
			if uint64(r.Len()) < length {
				return nil, io.ErrUnexpectedEOF
			}
			buf := make([]byte, length)
			if _, err := io.ReadFull(r, buf); err != nil {
				return nil, err
			}
			fields = append(fields, protoField{fieldNum: fieldNum, wireType: wireType, data: buf})
		default:
			return nil, fmt.Errorf("wire type não suportado: %d para campo %d", wireType, fieldNum)
		}
	}
	return fields, nil
}

// PackCRX empacota um mapa de arquivos (relativos à raiz da extensão) em um arquivo CRX3 assinado.
func PackCRX(files map[string][]byte, privKey *rsa.PrivateKey) ([]byte, error) {
	if privKey == nil {
		return nil, errors.New("chave privada não pode ser nula")
	}

	spkiDER, err := PublicKeySPKIDER(&privKey.PublicKey)
	if err != nil {
		return nil, fmt.Errorf("falha ao exportar chave pública SPKI: %w", err)
	}

	// 1. Gera o arquivo ZIP em memória
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	for name, content := range files {
		fw, err := zw.Create(name)
		if err != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("falha ao adicionar arquivo %q ao zip: %w", name, err)
		}
		if _, err := fw.Write(content); err != nil {
			_ = zw.Close()
			return nil, fmt.Errorf("falha ao escrever arquivo %q no zip: %w", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("falha ao fechar zip writer: %w", err)
	}
	zipBytes := zipBuf.Bytes()

	// 2. Constrói a submensagem AsymmetricKeyInfo
	// field 1 = public_key (bytes SPKI DER)
	// field 2 = signature_algorithm (varint 5 = SHA256_WITH_RSA)
	var asymKeyInfo []byte
	asymKeyInfo = append(asymKeyInfo, encodeBytesField(1, spkiDER)...)
	asymKeyInfo = append(asymKeyInfo, encodeVarintField(2, 5)...)

	// 3. Constrói a submensagem SignedData
	// field 1 = crx_id (SHA256 da pubkey SPKI, 32 bytes)
	// field 2 = asymmetric_key_info (bytes)
	crxIDHash := sha256.Sum256(spkiDER)
	var signedData []byte
	signedData = append(signedData, encodeBytesField(1, crxIDHash[:])...)
	signedData = append(signedData, encodeBytesField(2, asymKeyInfo)...)

	// 4. Assina os bytes de SignedData com RSA-SHA256 (PKCS1v15)
	sigHash := sha256.Sum256(signedData)
	signature, err := rsa.SignPKCS1v15(rand.Reader, privKey, crypto.SHA256, sigHash[:])
	if err != nil {
		return nil, fmt.Errorf("falha ao assinar CRX3: %w", err)
	}

	// 5. Constrói o cabeçalho CrxFileHeader
	// field 1 = SignedData (bytes)
	// field 10000006 = sha256_with_rsa assinatura (bytes)
	var headerProto []byte
	headerProto = append(headerProto, encodeBytesField(1, signedData)...)
	headerProto = append(headerProto, encodeBytesField(10000006, signature)...)

	// 6. Monta o arquivo binário CRX3 final:
	// - 4 bytes magic: "Cr24"
	// - 4 bytes version: 3 (uint32 LE)
	// - 4 bytes header size: len(headerProto) (uint32 LE)
	// - N bytes: headerProto
	// - M bytes: zipBytes
	totalSize := 4 + 4 + 4 + len(headerProto) + len(zipBytes)
	crx := make([]byte, totalSize)

	copy(crx[0:4], crx3Magic)
	binary.LittleEndian.PutUint32(crx[4:8], 3)
	binary.LittleEndian.PutUint32(crx[8:12], uint32(len(headerProto)))
	copy(crx[12:12+len(headerProto)], headerProto)
	copy(crx[12+len(headerProto):], zipBytes)

	return crx, nil
}

// VerifyCRX valida a estrutura, assinatura RSA-SHA256, hash de ID e integridade do arquivo CRX3.
func VerifyCRX(crxBytes []byte, pubKey *rsa.PublicKey) error {
	if len(crxBytes) < 12 {
		return errors.New("arquivo CRX muito curto para cabeçalho mínimo")
	}

	// 1. Checa magic "Cr24"
	if !bytes.Equal(crxBytes[0:4], crx3Magic) {
		return fmt.Errorf("magic inválido: %v (esperado Cr24)", crxBytes[0:4])
	}

	// 2. Checa versão 3
	version := binary.LittleEndian.Uint32(crxBytes[4:8])
	if version != 3 {
		return fmt.Errorf("versão CRX não suportada: %d (esperada 3)", version)
	}

	// 3. Lê tamanho do cabeçalho
	headerSize := binary.LittleEndian.Uint32(crxBytes[8:12])
	if uint64(len(crxBytes)) < uint64(12)+uint64(headerSize) {
		return errors.New("arquivo truncado: cabeçalho ultrapassa o tamanho total")
	}

	headerProto := crxBytes[12 : 12+headerSize]
	zipBytes := crxBytes[12+headerSize:]

	// 4. Decodifica CrxFileHeader
	headerFields, err := decodeProtoFields(headerProto)
	if err != nil {
		return fmt.Errorf("falha ao decodificar cabeçalho protobuf: %w", err)
	}

	var signedDataBytes []byte
	var signatureBytes []byte

	for _, f := range headerFields {
		switch f.fieldNum {
		case 1:
			signedDataBytes = f.data
		case 10000006:
			signatureBytes = f.data
		}
	}

	if len(signedDataBytes) == 0 {
		return errors.New("campo signed_data ausente no cabeçalho CRX3")
	}
	if len(signatureBytes) == 0 {
		return errors.New("assinatura sha256_with_rsa ausente no cabeçalho CRX3")
	}

	// 5. Decodifica SignedData
	sdFields, err := decodeProtoFields(signedDataBytes)
	if err != nil {
		return fmt.Errorf("falha ao decodificar SignedData: %w", err)
	}

	var crxID []byte
	var asymKeyInfoBytes []byte

	for _, f := range sdFields {
		switch f.fieldNum {
		case 1:
			crxID = f.data
		case 2:
			asymKeyInfoBytes = f.data
		}
	}

	if len(crxID) != 32 {
		return fmt.Errorf("tamanho do crx_id inválido (%d bytes, esperado 32)", len(crxID))
	}

	asymFields, err := decodeProtoFields(asymKeyInfoBytes)
	if err != nil {
		return fmt.Errorf("falha ao decodificar AsymmetricKeyInfo: %w", err)
	}

	var spkiDER []byte
	var sigAlgo uint64
	for _, f := range asymFields {
		switch f.fieldNum {
		case 1:
			spkiDER = f.data
		case 2:
			sigAlgo = f.val
		}
	}

	if len(spkiDER) == 0 {
		return errors.New("chave pública SPKI ausente no AsymmetricKeyInfo")
	}
	if sigAlgo != 5 {
		return fmt.Errorf("algoritmo de assinatura não suportado: %d (esperado 5=SHA256_WITH_RSA)", sigAlgo)
	}

	// Confere se o crxID é exatamente SHA256(spkiDER)
	expectedIDHash := sha256.Sum256(spkiDER)
	if !bytes.Equal(crxID, expectedIDHash[:]) {
		return errors.New("crx_id no cabeçalho não confere com SHA256 da chave pública")
	}

	// Extrai a chave pública do pacote
	extractedAny, err := x509.ParsePKIXPublicKey(spkiDER)
	if err != nil {
		return fmt.Errorf("falha ao parsear chave pública do CRX: %w", err)
	}
	extractedPub, ok := extractedAny.(*rsa.PublicKey)
	if !ok {
		return errors.New("chave pública no CRX não é RSA")
	}

	// Se uma chave pública externa foi fornecida, valida correspondência
	if pubKey != nil {
		if extractedPub.N.Cmp(pubKey.N) != 0 || extractedPub.E != pubKey.E {
			return errors.New("chave pública do pacote CRX não corresponde à chave pública esperada")
		}
	}

	// 6. Valida assinatura RSA-SHA256 sobre SignedData
	signedDataHash := sha256.Sum256(signedDataBytes)
	if err := rsa.VerifyPKCS1v15(extractedPub, crypto.SHA256, signedDataHash[:], signatureBytes); err != nil {
		return fmt.Errorf("assinatura RSA do CRX inválida: %w", err)
	}

	// 7. Valida integridade do ZIP
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		return fmt.Errorf("payload do CRX não é um arquivo ZIP válido: %w", err)
	}
	if len(zr.File) == 0 {
		return errors.New("payload ZIP do CRX está vazio")
	}

	return nil
}

// GenerateUpdateXML gera o manifesto XML de atualização GUpdate compatível com o protocolo Chromium.
func GenerateUpdateXML(extensionID, baseURL, version string) string {
	baseURL = strings.TrimRight(baseURL, "/")
	return fmt.Sprintf(`<gupdate xmlns="http://www.google.com/update2/response" protocol="2.0"><app appid="%s"><updatecheck codebase="%s/ext.crx" version="%s" status="ok"/></app></gupdate>`, extensionID, baseURL, version)
}
