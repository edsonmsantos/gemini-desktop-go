//go:build windows

package agentauth

import (
	"encoding/json"
	"strings"
	"syscall"
	"unsafe"
)

type credentialW struct {
	Flags              uint32
	Type               uint32
	TargetName         *uint16
	Comment            *uint16
	LastWritten        filetime
	CredentialBlobSize uint32
	CredentialBlob     *byte
	Persist            uint32
	AttributeCount     uint32
	Attributes         uintptr
	TargetAlias        *uint16
	UserName           *uint16
}

type filetime struct {
	LowDateTime  uint32
	HighDateTime uint32
}

var (
	advapi32      = syscall.NewLazyDLL("advapi32.dll")
	procCredReadW = advapi32.NewProc("CredReadW")
	procCredFree  = advapi32.NewProc("CredFree")
)

// readCredential lê o blob JSON da credencial genérica `target`.
// supported indica se a plataforma permite a verificação.
func readCredential(target string) (account string, ok bool, supported bool) {
	name, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return "", false, true
	}

	var cred *credentialW
	// CRED_TYPE_GENERIC = 1
	r, _, _ := procCredReadW.Call(
		uintptr(unsafe.Pointer(name)),
		uintptr(1),
		uintptr(0),
		uintptr(unsafe.Pointer(&cred)),
	)
	if r == 0 || cred == nil {
		return "", false, true
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(cred)))

	if cred.CredentialBlobSize == 0 || cred.CredentialBlob == nil {
		return "", true, true
	}

	blob := unsafe.Slice((*byte)(unsafe.Pointer(cred.CredentialBlob)), cred.CredentialBlobSize)
	var parsed struct {
		Email      string `json:"id_token_email"`
		IDToken    string `json:"id_token"`
		AuthMethod string `json:"auth_method"`
	}
	// O blob pode conter apenas o token; a existência já é o sinal de login.
	_ = json.Unmarshal(blob, &parsed)
	return strings.TrimSpace(parsed.Email), true, true
}

// ReadIDToken devolve o ID token do Google presente no blob da credencial,
// quando ele existe. Usado pela verificação de licença.
func ReadIDToken(target string) (idToken string, email string, ok bool) {
	name, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return "", "", false
	}

	var cred *credentialW
	r, _, _ := procCredReadW.Call(
		uintptr(unsafe.Pointer(name)),
		uintptr(1),
		uintptr(0),
		uintptr(unsafe.Pointer(&cred)),
	)
	if r == 0 || cred == nil {
		return "", "", false
	}
	defer procCredFree.Call(uintptr(unsafe.Pointer(cred)))

	if cred.CredentialBlobSize == 0 || cred.CredentialBlob == nil {
		return "", "", false
	}

	blob := unsafe.Slice((*byte)(unsafe.Pointer(cred.CredentialBlob)), cred.CredentialBlobSize)
	var parsed struct {
		Email   string `json:"id_token_email"`
		IDToken string `json:"id_token"`
	}
	if err := json.Unmarshal(blob, &parsed); err != nil {
		return "", "", false
	}

	idToken = strings.TrimSpace(parsed.IDToken)
	if idToken == "" {
		return "", strings.TrimSpace(parsed.Email), false
	}
	return idToken, strings.TrimSpace(parsed.Email), true
}
