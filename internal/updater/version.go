package updater

// AppVersion é a versão da aplicação usada nas verificações de atualização.
//
// Em builds de release é sobrescrita via linker:
//
//	go build -ldflags "-X geminidesktop-go/internal/updater.AppVersion=0.5.0" ...
//
// O valor padrão deve acompanhar o campo productVersion do wails.json.
var AppVersion = "0.5.18"
