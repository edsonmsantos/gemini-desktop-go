package relay

import "strings"

func RenderDashboardHTML(defaultToken string) string {
	return strings.ReplaceAll(dashboardHTML, "__TOKEN__", defaultToken)
}

const dashboardHTML = `<!DOCTYPE html>
<html lang="pt-BR">
<head>
  <meta charset="UTF-8">
  <meta name="viewport" content="width=device-width, initial-scale=1.0">
  <title>Browser Bridge — Gerenciador de Cache 48h</title>
  <style>
    :root {
      --bg: #090d16;
      --card-bg: #111827;
      --card-border: rgba(255, 255, 255, 0.08);
      --primary: #3b82f6;
      --success: #10b981;
      --warning: #f59e0b;
      --danger: #ef4444;
      --purple: #8b5cf6;
      --text: #f9fafb;
      --text-muted: #9ca3af;
    }
    * { box-sizing: border-box; margin: 0; padding: 0; font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif; }
    body { background: var(--bg); color: var(--text); padding: 24px; min-height: 100vh; }
    .container { max-width: 1400px; margin: 0 auto; }
    header { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 16px; padding-bottom: 20px; border-bottom: 1px solid var(--card-border); margin-bottom: 24px; }
    .title-area h1 { font-size: 1.8rem; font-weight: 800; display: flex; align-items: center; gap: 10px; }
    .title-area p { color: var(--text-muted); font-size: 0.92rem; margin-top: 4px; }
    .header-actions { display: flex; gap: 10px; }
    button { padding: 8px 14px; border-radius: 8px; border: 1px solid var(--card-border); font-size: 0.88rem; font-weight: 600; cursor: pointer; display: inline-flex; align-items: center; gap: 6px; transition: all 0.15s ease; }
    .btn-primary { background: var(--primary); color: #fff; border: 0; }
    .btn-primary:hover { background: #2563eb; }
    .btn-danger { background: rgba(239, 68, 68, 0.15); color: #fca5a5; border-color: rgba(239, 68, 68, 0.3); }
    .btn-danger:hover { background: rgba(239, 68, 68, 0.3); }
    .btn-secondary { background: #1f2937; color: var(--text); }
    .btn-secondary:hover { background: #374151; }
    .stats-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 16px; margin-bottom: 24px; }
    .stat-card { background: var(--card-bg); border: 1px solid var(--card-border); border-radius: 12px; padding: 16px; }
    .stat-label { font-size: 0.78rem; text-transform: uppercase; color: var(--text-muted); font-weight: 700; letter-spacing: 0.05em; }
    .stat-val { font-size: 1.8rem; font-weight: 800; margin: 4px 0; }
    .stat-sub { font-size: 0.8rem; color: var(--text-muted); }
    .filter-bar { background: var(--card-bg); border: 1px solid var(--card-border); border-radius: 12px; padding: 16px; margin-bottom: 24px; display: flex; gap: 16px; flex-wrap: wrap; align-items: center; }
    .filter-group { flex: 1; min-width: 200px; }
    .filter-group label { display: block; font-size: 0.8rem; font-weight: 600; color: var(--text-muted); margin-bottom: 6px; }
    input[type=text], select { width: 100%; padding: 9px 12px; border-radius: 8px; background: #0b1120; border: 1px solid var(--card-border); color: var(--text); font-size: 0.9rem; outline: none; }
    input[type=text]:focus, select:focus { border-color: var(--primary); }
    .entries-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(380px, 1fr)); gap: 16px; }
    .entry-card { background: var(--card-bg); border: 1px solid var(--card-border); border-radius: 12px; padding: 18px; display: flex; flex-direction: column; justify-content: space-between; gap: 12px; position: relative; }
    .entry-card:hover { border-color: rgba(255, 255, 255, 0.2); }
    .entry-header { display: flex; justify-content: space-between; align-items: flex-start; gap: 8px; }
    .badge { font-size: 0.72rem; padding: 3px 8px; border-radius: 6px; font-weight: 700; text-transform: uppercase; letter-spacing: 0.05em; }
    .badge-api_data { background: rgba(139, 92, 246, 0.2); color: #c4b5fd; }
    .badge-interactives { background: rgba(59, 130, 246, 0.2); color: #93c5fd; }
    .badge-screenshot, .badge-som_screenshot { background: rgba(245, 158, 11, 0.2); color: #fcd34d; }
    .badge-content { background: rgba(16, 185, 129, 0.2); color: #6ee7b7; }
    .badge-html { background: rgba(107, 114, 128, 0.2); color: #d1d5db; }
    .badge-snapshot { background: rgba(14, 165, 233, 0.2); color: #7dd3fc; }
    .entry-title { font-size: 0.98rem; font-weight: 700; color: #fff; margin-bottom: 2px; }
    .entry-url { font-size: 0.8rem; color: var(--primary); text-decoration: none; word-break: break-all; }
    .entry-meta { display: flex; gap: 12px; font-size: 0.78rem; color: var(--text-muted); margin: 6px 0; }
    .entry-preview { background: #080c14; padding: 10px; border-radius: 8px; font-family: monospace; font-size: 0.8rem; color: #94a3b8; max-height: 120px; overflow: hidden; word-break: break-all; }
    .entry-thumb { width: 100%%; max-height: 180px; object-fit: cover; border-radius: 8px; cursor: pointer; border: 1px solid var(--card-border); }
    .entry-actions { display: flex; justify-content: space-between; align-items: center; border-top: 1px solid var(--card-border); padding-top: 10px; margin-top: 6px; }
    .modal-overlay { position: fixed; inset: 0; background: rgba(0, 0, 0, 0.8); display: none; align-items: center; justify-content: center; z-index: 1000; padding: 20px; }
    .modal-content { background: var(--card-bg); border: 1px solid var(--card-border); border-radius: 16px; width: 100%%; max-width: 900px; max-height: 90vh; display: flex; flex-direction: column; overflow: hidden; }
    .modal-header { padding: 16px 20px; border-bottom: 1px solid var(--card-border); display: flex; justify-content: space-between; align-items: center; }
    .modal-body { padding: 20px; overflow-y: auto; flex: 1; }
    .modal-image { max-width: 100%%; max-height: 400px; object-fit: contain; border-radius: 8px; margin-bottom: 16px; }
    .code-viewer { background: #080c14; padding: 14px; border-radius: 8px; font-family: monospace; font-size: 0.84rem; color: #cbd5e1; max-height: 350px; overflow: auto; white-space: pre-wrap; }
    .empty-state { text-align: center; padding: 48px; color: var(--text-muted); grid-column: 1 / -1; }
  </style>
</head>
<body>
<div class="container">
  <header>
    <div class="title-area">
      <h1>🗄️ Gerenciador de Cache (48 Horas)</h1>
      <p>Consultas, dados de API, prints e snapshots persistidos localmente em SQLite.</p>
    </div>
    <div class="header-actions">
      <button class="btn-secondary" onclick="loadAll()">🔄 Atualizar</button>
      <button class="btn-secondary" onclick="cleanExpired()">🧹 Limpar Expirados</button>
      <button class="btn-danger" onclick="clearAllCache()">🗑️ Limpar Todo o Cache</button>
    </div>
  </header>

  <div class="stats-grid">
    <div class="stat-card">
      <div class="stat-label">Total de Entradas</div>
      <div class="stat-val" id="stat-total" style="color: var(--primary);">0</div>
      <div class="stat-sub">Registros ativos (TTL 48h)</div>
    </div>
    <div class="stat-card">
      <div class="stat-label">Espaço em Disco</div>
      <div class="stat-val" id="stat-size" style="color: var(--success);">0 KB</div>
      <div class="stat-sub">SQLite WAL + Imagens</div>
    </div>
    <div class="stat-card">
      <div class="stat-label">Respostas de API</div>
      <div class="stat-val" id="stat-api" style="color: var(--purple);">0</div>
      <div class="stat-sub">JSON puro capturado</div>
    </div>
    <div class="stat-card">
      <div class="stat-label">Árvores & Snapshots</div>
      <div class="stat-val" id="stat-interactives" style="color: var(--primary);">0</div>
      <div class="stat-sub">Mapeamentos targetId</div>
    </div>
    <div class="stat-card">
      <div class="stat-label">Imagens & Prints</div>
      <div class="stat-val" id="stat-images" style="color: var(--warning);">0</div>
      <div class="stat-sub">Screenshots e SoM</div>
    </div>
  </div>

  <div class="filter-bar">
    <div class="filter-group">
      <label>Buscar no Conteúdo, Título ou URL</label>
      <input type="text" id="filter-query" placeholder="Busque por termo, CPF, nome, API, texto ou URL..." oninput="debounceQuery()">
    </div>
    <div class="filter-group" style="max-width: 240px;">
      <label>Domínio</label>
      <select id="filter-domain" onchange="loadEntries()">
        <option value="">Todos os Domínios</option>
      </select>
    </div>
    <div class="filter-group" style="max-width: 220px;">
      <label>Tipo de Conteúdo</label>
      <select id="filter-type" onchange="loadEntries()">
        <option value="">Todos os Tipos</option>
        <option value="api_data">api_data (JSON)</option>
        <option value="interactives">interactives (Árvore)</option>
        <option value="snapshot">snapshot (Snapshot v2)</option>
        <option value="screenshot">screenshot (Print)</option>
        <option value="som_screenshot">som_screenshot (SoM)</option>
        <option value="content">content (Texto)</option>
        <option value="html">html (Bruto)</option>
      </select>
    </div>
  </div>

  <div class="entries-grid" id="entries-container">
    <div class="empty-state">
      <h3>Carregando registros...</h3>
    </div>
  </div>
</div>

<div class="modal-overlay" id="detail-modal" onclick="if(event.target===this) closeModal()">
  <div class="modal-content">
    <div class="modal-header">
      <div>
        <h3 id="modal-title">Detalhes do Registro</h3>
        <span id="modal-badge" class="badge">CONTEÚDO</span>
      </div>
      <div style="display: flex; gap: 8px;">
        <button class="btn-secondary" onclick="copyModalContent()">📋 Copiar</button>
        <button class="btn-secondary" onclick="closeModal()">✕ Fechar</button>
      </div>
    </div>
    <div class="modal-body">
      <div id="modal-image-container" style="display: none; text-align: center;">
        <img id="modal-image" class="modal-image" src="" alt="Screenshot">
      </div>
      <div id="modal-payload-container">
        <pre class="code-viewer" id="modal-code"></pre>
      </div>
    </div>
  </div>
</div>

<script>
  const SERVER_TOKEN = "__TOKEN__";
  function getToken() {
    return new URLSearchParams(window.location.search).get('token') || SERVER_TOKEN;
  }
  function authUrl(path) {
    const t = getToken();
    const sep = path.includes('?') ? '&' : '?';
    return t ? path + sep + 'token=' + encodeURIComponent(t) : path;
  }

  let timer = null;
  let domainsSet = new Set();
  let currentModalText = "";

  function debounceQuery() {
    clearTimeout(timer);
    timer = setTimeout(loadEntries, 300);
  }

  async function loadStats() {
    try {
      const res = await fetch(authUrl('/api/stats'));
      const data = await res.json();
      document.getElementById('stat-total').textContent = data.totalEntries || 0;
      const sz = data.totalSizeBytes || 0;
      document.getElementById('stat-size').textContent = (sz / 1024 < 1024) 
        ? Math.round(sz / 1024) + ' KB' 
        : (sz / (1024*1024)).toFixed(2) + ' MB';
      
      const byType = data.entriesByType || {};
      document.getElementById('stat-api').textContent = byType.api_data || 0;
      document.getElementById('stat-interactives').textContent = (byType.interactives || 0) + (byType.snapshot || 0);
      document.getElementById('stat-images').textContent = (byType.screenshot || 0) + (byType.som_screenshot || 0);
    } catch (e) {
      console.error(e);
    }
  }

  async function loadEntries() {
    const q = document.getElementById('filter-query').value.trim();
    const domain = document.getElementById('filter-domain').value;
    const type = document.getElementById('filter-type').value;

    const params = new URLSearchParams();
    if (q) params.set('query', q);
    if (domain) params.set('domain', domain);
    if (type) params.set('contentType', type);
    params.set('limit', '60');

    try {
      const res = await fetch(authUrl('/api/query?' + params.toString()));
      const entries = await res.json();
      renderEntries(entries);
    } catch (e) {
      console.error(e);
    }
  }

  function renderEntries(entries) {
    const container = document.getElementById('entries-container');
    if (!entries || entries.length === 0) {
      container.innerHTML = '<div class="empty-state"><h3>Nenhum registro encontrado</h3><p>Não há itens no cache SQLite de 48h para os filtros atuais.</p></div>';
      return;
    }

    const domainSelect = document.getElementById('filter-domain');
    entries.forEach(e => {
      if (e.domain && !domainsSet.has(e.domain)) {
        domainsSet.add(e.domain);
        const opt = document.createElement('option');
        opt.value = e.domain;
        opt.textContent = e.domain;
        domainSelect.appendChild(opt);
      }
    });

    container.innerHTML = entries.map(e => {
      const imgTag = e.hasImage 
        ? '<img class="entry-thumb" src="' + authUrl('/api/image?id=' + e.id) + '" onclick="viewDetails(' + e.id + ')" loading="lazy">'
        : (e.payloadSnippet ? '<div class="entry-preview">' + escapeHtml(e.payloadSnippet) + '</div>' : '');

      return '<div class="entry-card">' +
        '<div>' +
          '<div class="entry-header">' +
            '<div>' +
              '<div class="entry-title">' + escapeHtml(e.title || "(sem título)") + '</div>' +
              '<a class="entry-url" href="' + escapeHtml(e.url) + '" target="_blank">' + escapeHtml(e.url) + '</a>' +
            '</div>' +
            '<span class="badge badge-' + e.contentType + '">' + e.contentType + '</span>' +
          '</div>' +
          '<div class="entry-meta">' +
            '<span>ID ' + e.id + '</span>' +
            '<span>' + e.ageMinutes + ' min atrás</span>' +
            '<span>~' + Math.round(e.sizeBytes / 1024) + ' KB</span>' +
          '</div>' +
          imgTag +
        '</div>' +
        '<div class="entry-actions">' +
          '<button class="btn-secondary" onclick="viewDetails(' + e.id + ')">🔍 Ver Detalhes</button>' +
          '<button class="btn-danger" onclick="deleteEntry(' + e.id + ')">🗑️ Excluir</button>' +
        '</div>' +
      '</div>';
    }).join('');
  }

  async function viewDetails(id) {
    try {
      const res = await fetch(authUrl('/api/entry?id=' + id + '&includeImage=true'));
      const d = await res.json();
      document.getElementById('modal-title').textContent = d.title || d.url;
      document.getElementById('modal-badge').textContent = d.contentType.toUpperCase();

      const imgContainer = document.getElementById('modal-image-container');
      const img = document.getElementById('modal-image');
      if (d.imageBase64) {
        img.src = 'data:' + d.mimeType + ';base64,' + d.imageBase64;
        imgContainer.style.display = 'block';
      } else {
        imgContainer.style.display = 'none';
      }

      currentModalText = d.payload || '';
      document.getElementById('modal-code').textContent = currentModalText;
      document.getElementById('detail-modal').style.display = 'flex';
    } catch (e) {
      alert('Erro ao carregar detalhes: ' + e);
    }
  }

  function closeModal() {
    document.getElementById('detail-modal').style.display = 'none';
  }

  function copyModalContent() {
    navigator.clipboard.writeText(currentModalText).then(() => alert('Conteúdo copiado!'));
  }

  async function deleteEntry(id) {
    if (!confirm('Deseja excluir o registro ' + id + '?')) return;
    try {
      await fetch(authUrl('/api/delete?id=' + id), { method: 'POST' });
      loadAll();
    } catch (e) {
      alert('Erro: ' + e);
    }
  }

  async function cleanExpired() {
    try {
      const res = await fetch(authUrl('/api/clean-expired'), { method: 'POST' });
      const data = await res.json();
      alert('Limpos ' + data.cleaned + ' registros expirados (>48h).');
      loadAll();
    } catch (e) {
      alert('Erro: ' + e);
    }
  }

  async function clearAllCache() {
    if (!confirm('ATENÇÃO: Deseja apagar TODO o cache SQLite e imagens do disco?')) return;
    try {
      await fetch(authUrl('/api/clear-all'), { method: 'POST' });
      alert('Todo o cache foi limpo.');
      loadAll();
    } catch (e) {
      alert('Erro: ' + e);
    }
  }

  function escapeHtml(str) {
    return String(str || '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;');
  }

  function loadAll() {
    loadStats();
    loadEntries();
  }

  loadAll();
</script>
</body>
</html>`
