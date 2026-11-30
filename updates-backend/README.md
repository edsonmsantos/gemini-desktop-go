# Servidor de Auto-Atualização — Gemini Desktop (PHP + SQLite)

Backend minimalista e seguro para distribuição e auto-atualização do Gemini Desktop (Linux e Windows).
Construído com zero dependências externas (PHP puro + PDO SQLite WAL).

---

## 🚀 Arquitetura e Rotas

1. `GET /api/latest?app=geminidesktop&os={linux|windows}&arch={amd64|arm64}`
   - Retorna o manifesto da versão ativa mais recente:
   ```json
   {
     "upToDate": false,
     "app": "geminidesktop",
     "version": "0.4.2",
     "url": "/api/download/1",
     "sha256": "8a35...",
     "size": 18456200,
     "notes": "Correções e melhorias de performance",
     "releasedAt": "2026-11-29 21:00:00"
   }
   ```
   - Se não houver versão publicada ou ativa: `{"upToDate": true}`.

2. `GET /api/download/{id}`
   - Faz o download seguro do binário verificado (com `Content-Length`, `Content-Type: application/octet-stream` e proteção estrita contra *path traversal*).

3. `POST /api/publish` (Protegido por `X-Update-Token`)
   - Multipart com `app`, `os`, `arch`, `version`, `notes` e `file`.
   - O servidor calcula o hash SHA-256 e tamanho como fonte oficial da verdade, armazena no diretório isolado `data/` e insere o registro no SQLite.

4. `POST /api/deactivate` (Protegido por `X-Update-Token`)
   - Desativa um release específico por `id` ou tupla `app, os, arch, version`, permitindo rollback imediato de distribuição.

---

## 📦 Deploy na VPS (Ubuntu / Debian + Nginx + PHP-FPM)

### 1. Pré-requisitos na VPS
```bash
sudo apt update
sudo apt install -y php-fpm php-sqlite3 nginx curl
```

### 2. Enviar arquivos e configurar permissões
```bash
# Na sua máquina local:
rsync -avz --exclude 'config.php' --exclude 'data' updates-backend/ usuario@vps:/var/www/gemini-updates/

# Na VPS:
cd /var/www/gemini-updates
cp config.example.php config.php
mkdir -p data
sudo chown -R www-data:www-data /var/www/gemini-updates
sudo chmod -R 775 /var/www/gemini-updates/data
```

### 3. Gerar Token de Publicação
Gere um token forte e salve no `config.php`:
```bash
openssl rand -hex 32
# Edite o config.php e substitua 'CHANGE_ME_SECRET_TOKEN' pelo token gerado
```

### 4. Configuração do Nginx
Crie `/etc/nginx/sites-available/gemini-updates`:
```nginx
server {
    listen 80;
    server_name updates.seudominio.com; # ou ip/porta dedicada

    root /var/www/gemini-updates/public;
    index index.php;

    client_max_body_size 120M; # Permite upload de binários desktop

    # Bloqueio estrito de acesso a dados internos e códigos de apoio
    location ~ ^/(data|src|config) {
        deny all;
        return 404;
    }

    location / {
        try_files $uri $uri/ /index.php?$query_string;
    }

    location ~ \.php$ {
        include snippets/fastcgi-php.conf;
        fastcgi_pass unix:/run/php/php8.3-fpm.sock; # Ajuste para a versão do seu PHP
        fastcgi_param SCRIPT_FILENAME $document_root$fastcgi_script_name;
        include fastcgi_params;
    }
}
```
Ative o site e reinicie o Nginx:
```bash
sudo ln -s /etc/nginx/sites-available/gemini-updates /etc/nginx/sites-enabled/
sudo nginx -t && sudo systemctl reload nginx
```

---

## 🛠️ Publicando um Novo Release

Você pode utilizar o script `publish.sh`:
```bash
export UPDATE_TOKEN="seu_token_secreto_gerado"
export GEMINI_DESKTOP_UPDATE_URL="https://updates.seudominio.com"

# Publicando binário Linux já compilado:
./publish.sh \
  --version 0.4.2 \
  --os linux \
  --arch amd64 \
  --binary ../build/bin/geminidesktop-go \
  --notes "Adicionado suporte a auto-atualização"

# Ou via curl diretamente:
curl -X POST https://updates.seudominio.com/api/publish \
  -H "X-Update-Token: $UPDATE_TOKEN" \
  -F "app=geminidesktop" \
  -F "os=linux" \
  -F "arch=amd64" \
  -F "version=0.4.2" \
  -F "notes=Release oficial" \
  -F "file=@/caminho/para/o/binario"
```

> [!NOTE]
> **Cross-compilação para Windows (.exe):**
> A compilação cruzada de binários Wails Linux -> Windows requer `x86_64-w64-mingw32-gcc` e ferramentas CGO Windows. Em ambientes sem a toolchain CGO Windows instalada, utilize uma máquina Windows nativa ou GitHub Actions CI para gerar o `.exe` antes de executar o `./publish.sh`.
