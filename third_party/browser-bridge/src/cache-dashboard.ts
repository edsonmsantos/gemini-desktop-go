export function renderCacheDashboardHtml(): string {
  return `<!DOCTYPE html>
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

    body {
      background: var(--bg);
      color: var(--text);
      padding: 24px;
      min-height: 100vh;
    }

    .container { max-width: 1400px; margin: 0 auto; }

    header {
      display: flex;
      justify-content: space-between;
      align-items: center;
      flex-wrap: wrap;
      gap: 16px;
      padding-bottom: 20px;
      border-bottom: 1px solid var(--card-border);
      margin-bottom: 24px;
    }

    .title-area h1 {
      font-size: 1.8rem;
      font-weight: 800;
      display: flex;
      align-items: center;
      gap: 10px;
    }

    .title-area p { color: var(--text-muted); font-size: 0.92rem; margin-top: 4px; }

    .header-actions { display: flex; gap: 10px; }

    button {
      padding: 8px 14px;
      border-radius: 8px;
      border: 1px solid var(--card-border);
      font-size: 0.88rem;
      font-weight: 600;
      cursor: pointer;
      display: inline-flex;
      align-items: center;
      gap: 6px;
      transition: all 0.15s ease;
    }

    .btn-primary { background: var(--primary); color: #fff; border: 0; }
    .btn-primary:hover { background: #2563eb; }
    .btn-danger { background: rgba(239, 68, 68, 0.15); color: #fca5a5; border-color: rgba(239, 68, 68, 0.3); }
    .btn-danger:hover { background: rgba(239, 68, 68, 0.3); }
    .btn-secondary { background: #1f2937; color: var(--text); }
    .btn-secondary:hover { background: #374151; }

    /* Stats Grid */
    .stats-grid {
      display: grid;
      grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
      gap: 16px;
      margin-bottom: 24px;
    }

    .stat-card {
      background: var(--card-bg);
      border: 1px solid var(--card-border);
      border-radius: 12px;
      padding: 16px;
    }

    .stat-label { font-size: 0.78rem; text-transform: uppercase; color: var(--text-muted); font-weight: 700; letter-spacing: 0.05em; }
    .stat-val { font-size: 1.8rem; font-weight: 800; margin: 4px 0; }
    .stat-sub { font-size: 0.8rem; color: var(--text-muted); }

    /* Filters Bar */
    .filter-bar {
      background: var(--card-bg);
      border: 1px solid var(--card-border);
      border-radius: 12px;
      padding: 16px;
      margin-bottom: 24px;
      display: flex;
      gap: 16px;
      flex-wrap: wrap;
      align-items: center;
    }

    .filter-group { flex: 1; min-width: 200px; }
    .filter-group label { display: block; font-size: 0.8rem; font-weight: 600; color: var(--text-muted); margin-bottom: 6px; }

    input[type=text], select {
      width: 100%;
      padding: 9px 12px;
      border-radius: 8px;
      background: #0b1120;
      border: 1px solid var(--card-border);
      color: var(--text);
      font-size: 0.9rem;
      outline: none;
    }

    input[type=text]:focus, select:focus { border-color: var(--primary); }

    /* Entries Grid */
    .entries-grid {
      display: grid;
      grid-template-columns: repeat(auto-fill, minmax(380px, 1fr));
      gap: 16px;
    }

    .entry-card {
      background: var(--card-bg);
      border: 1px solid var(--card-border);
      border-radius: 12px;
      padding: 18px;
      display: flex;
      flex-direction: column;
      justify-content: space-between;
      gap: 12px;
      position: relative;
      transition: border-color 0.15s ease, transform 0.15s ease;
    }

    .entry-card:hover {
      border-color: rgba(255, 255, 255, 0.2);
      transform: translateY(-2px);
    }

    .entry-header {
      display: flex;
      justify-content: space-between;
      align-items: flex-start;
      gap: 10px;
    }

    .badge {
      display: inline-block;
      padding: 3px 8px;
      border-radius: 6px;
      font-size: 0.74rem;
      font-weight: 700;
      text-transform: uppercase;
      letter-spacing: 0.04em;
    }

    .badge-api_data { background: rgba(139, 92, 246, 0.2); color: #c4b5fd; border: 1px solid rgba(139, 92, 246, 0.4); }
    .badge-interactives { background: rgba(59, 130, 246, 0.2); color: #93c5fd; border: 1px solid rgba(59, 130, 246, 0.4); }
    .badge-screenshot, .badge-som_screenshot { background: rgba(16, 185, 129, 0.2); color: #6ee7b7; border: 1px solid rgba(16, 185, 129, 0.4); }
    .badge-content { background: rgba(156, 163, 175, 0.2); color: #d1d5db; border: 1px solid rgba(156, 163, 175, 0.4); }
    .badge-html { background: rgba(245, 158, 11, 0.2); color: #fde68a; border: 1px solid rgba(245, 158, 11, 0.4); }

    .entry-time { font-size: 0.78rem; color: var(--text-muted); }

    .entry-title { font-size: 1rem; font-weight: 700; color: #fff; margin-bottom: 2px; }
    .entry-url { font-size: 0.8rem; color: var(--primary); text-decoration: none; word-break: break-all; }
    .entry-url:hover { text-decoration: underline; }

    .entry-preview {
      background: #0b1120;
      border: 1px solid rgba(255, 255, 255, 0.05);
      border-radius: 8px;
      padding: 10px;
      font-size: 0.8rem;
      color: #94a3b8;
      font-family: ui-monospace, monospace;
      max-height: 85px;
      overflow: hidden;
      white-space: pre-wrap;
      word-break: break-all;
    }

    .entry-thumb {
      width: 100%;
      height: 120px;
      border-radius: 8px;
      object-fit: cover;
      border: 1px solid rgba(255, 255, 255, 0.1);
      cursor: pointer;
    }

    .entry-footer {
      display: flex;
      justify-content: space-between;
      align-items: center;
      padding-top: 10px;
      border-top: 1px solid rgba(255, 255, 255, 0.05);
      font-size: 0.8rem;
      color: var(--text-muted);
    }

    .entry-actions { display: flex; gap: 8px; }

    /* Modal / Drawer */
    .modal-overlay {
      position: fixed;
      inset: 0;
      background: rgba(0, 0, 0, 0.75);
      backdrop-filter: blur(4px);
      display: none;
      justify-content: center;
      align-items: center;
      padding: 24px;
      z-index: 100;
    }

    .modal-overlay.active { display: flex; }

    .modal-content {
      background: #111827;
      border: 1px solid var(--card-border);
      border-radius: 16px;
      width: 100%;
      max-width: 900px;
      max-height: 85vh;
      display: flex;
      flex-direction: column;
      overflow: hidden;
      box-shadow: 0 25px 50px -12px rgba(0, 0, 0, 0.7);
    }

    .modal-header {
      padding: 18px 24px;
      border-bottom: 1px solid var(--card-border);
      display: flex;
      justify-content: space-between;
      align-items: center;
    }

    .modal-body {
      padding: 24px;
      overflow-y: auto;
      flex: 1;
      display: flex;
      flex-direction: column;
      gap: 16px;
    }

    .modal-meta-grid {
      display: grid;
      grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
      gap: 12px;
      background: #0b1120;
      padding: 14px;
      border-radius: 10px;
      font-size: 0.84rem;
    }

    .modal-meta-item strong { color: var(--text-muted); display: block; font-size: 0.75rem; text-transform: uppercase; }

    pre.code-viewer {
      background: #070b13;
      border: 1px solid var(--card-border);
      border-radius: 10px;
      padding: 16px;
      color: #cbd5e1;
      font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
      font-size: 0.85rem;
      white-space: pre-wrap;
      word-break: break-all;
      max-height: 450px;
      overflow-y: auto;
    }

    .modal-image {
      max-width: 100%;
      max-height: 500px;
      border-radius: 8px;
      border: 1px solid var(--card-border);
      object-fit: contain;
      margin: 0 auto;
      display: block;
    }

    .empty-state {
      text-align: center;
      padding: 60px 20px;
      color: var(--text-muted);
      grid-column: 1 / -1;
    }

    .empty-state h3 { font-size: 1.2rem; color: #fff; margin-bottom: 8px; }
  </style>
</head>
<body>

<div class="container">
  <!-- Header -->
  <header>
    <div class="title-area">
      <h1>🗄️ Gerenciador de Cache (48 Horas)</h1>
      <p>Consultas, dados estruturados de API e capturas preservados localmente em SQLite para auditoria e zero-token replay.</p>
    </div>
    <div class="header-actions">
      <button class="btn-secondary" onclick="loadAll()">🔄 Atualizar</button>
      <button class="btn-secondary" onclick="cleanExpired()">🧹 Limpar Expirados</button>
      <button class="btn-danger" onclick="clearAllCache()">🗑️ Limpar Todo o Cache</button>
    </div>
  </header>

  <!-- Stats Grid -->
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
      <div class="stat-label">Árvores Interativas</div>
      <div class="stat-val" id="stat-interactives" style="color: var(--primary);">0</div>
      <div class="stat-sub">Mapeamentos targetId</div>
    </div>
    <div class="stat-card">
      <div class="stat-label">Imagens & Prints</div>
      <div class="stat-val" id="stat-images" style="color: var(--warning);">0</div>
      <div class="stat-sub">Screenshots e SoM</div>
    </div>
  </div>

  <!-- Filters Bar -->
  <div class="filter-bar">
    <div class="filter-group">
      <label>Buscar no Conteúdo, Título ou URL</label>
      <input type="text" id="filter-query" placeholder="Busque por CPF, nome, termo na API, texto ou URL..." oninput="debounceQuery()">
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
        <option value="screenshot">screenshot (Print)</option>
        <option value="som_screenshot">som_screenshot (SoM)</option>
        <option value="content">content (Texto)</option>
        <option value="html">html (Bruto)</option>
      </select>
    </div>
  </div>

  <!-- Entries Grid -->
  <div class="entries-grid" id="entries-container">
    <div class="empty-state">
      <h3>Carregando registros...</h3>
    </div>
  </div>
</div>

<!-- Modal Drawer -->
<div class="modal-overlay" id="detail-modal" onclick="if(event.target===this) closeModal()">
  <div class="modal-content">
    <div class="modal-header">
      <div>
        <h3 id="modal-title">Detalhes do Registro</h3>
        <span id="modal-badge" class="badge">API_DATA</span>
      </div>
      <div style="display: flex; gap: 8px;">
        <button class="btn-secondary" id="modal-copy-btn" onclick="copyModalContent()">📋 Copiar</button>
        <button class="btn-secondary" onclick="closeModal()">✕ Fechar</button>
      </div>
    </div>
    <div class="modal-body">
      <div class="modal-meta-grid">
        <div class="modal-meta-item">
          <strong>ID / Idade</strong>
          <span id="modal-id">-</span>
        </div>
        <div class="modal-meta-item">
          <strong>Domínio / URL</strong>
          <a id="modal-url" href="#" target="_blank" style="color: var(--primary); text-decoration: none; word-break: break-all;">-</a>
        </div>
        <div class="modal-meta-item">
          <strong>Tamanho / Tokens</strong>
          <span id="modal-size">-</span>
        </div>
        <div class="modal-meta-item">
          <strong>Data de Gravação</strong>
          <span id="modal-date">-</span>
        </div>
      </div>

      <div id="modal-image-container" style="display: none; text-align: center;">
        <img id="modal-image" class="modal-image" src="" alt="Screenshot">
        <div style="margin-top: 10px;">
          <a id="modal-download-btn" class="btn-primary" style="text-decoration: none; padding: 6px 14px;" download>⬇️ Baixar Imagem</a>
        </div>
      </div>

      <div id="modal-payload-container">
        <strong style="color: var(--text-muted); font-size: 0.8rem; text-transform: uppercase;">Conteúdo / Payload:</strong>
        <pre class="code-viewer" id="modal-code"></pre>
      </div>
    </div>
  </div>
</div>

<script>
  let timer = null;
  let domainsSet = new Set();
  let currentModalText = "";

  function debounceQuery() {
    clearTimeout(timer);
    timer = setTimeout(loadEntries, 300);
  }

  async function loadStats() {
    try {
      const res = await fetch('/api/stats');
      const data = await res.json();
      document.getElementById('stat-total').textContent = data.totalEntries;
      document.getElementById('stat-size').textContent = (data.totalSizeBytes / 1024 < 1024) 
        ? Math.round(data.totalSizeBytes / 1024) + ' KB' 
        : (data.totalSizeBytes / (1024*1024)).toFixed(2) + ' MB';
      
      document.getElementById('stat-api').textContent = data.entriesByType.api_data || 0;
      document.getElementById('stat-interactives').textContent = data.entriesByType.interactives || 0;
      document.getElementById('stat-images').textContent = (data.entriesByType.screenshot || 0) + (data.entriesByType.som_screenshot || 0);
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
      const res = await fetch('/api/query?' + params.toString());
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
        ? \`<img class="entry-thumb" src="/api/image?id=\${e.id}" onclick="viewDetails(\${e.id})" loading="eager">\`
        : (e.payloadSnippet ? \`<div class="entry-preview">\${escapeHtml(e.payloadSnippet)}</div>\` : '');

      return \`
        <div class="entry-card">
          <div>
            <div class="entry-header">
              <span class="badge badge-\${e.contentType}">\${e.contentType}</span>
              <span class="entry-time">há \${e.ageMinutes} min</span>
            </div>
            <div style="margin-top: 10px;">
              <div class="entry-title">\${escapeHtml(e.title || '(Sem título)')}</div>
              <a class="entry-url" href="\${e.url}" target="_blank">\${escapeHtml(e.url)}</a>
            </div>
          </div>

          \${imgTag}

          <div class="entry-footer">
            <span>~\${Math.round(e.sizeBytes/1024)} KB (\${e.tokenEstimate} tok)</span>
            <div class="entry-actions">
              <button class="btn-secondary" onclick="viewDetails(\${e.id})">🔍 Detalhes</button>
              <button class="btn-danger" onclick="deleteEntry(\${e.id})">✕</button>
            </div>
          </div>
        </div>
      \`;
    }).join('');
  }

  async function viewDetails(id) {
    try {
      const res = await fetch('/api/entry?id=' + id);
      const e = await res.json();
      if (!e) return;

      document.getElementById('modal-title').textContent = e.title || '(Sem título)';
      document.getElementById('modal-badge').textContent = e.contentType;
      document.getElementById('modal-badge').className = 'badge badge-' + e.contentType;
      document.getElementById('modal-id').textContent = \`ID #\${e.id} (há \${Math.round((Date.now() - e.createdAt)/60000)} min)\`;
      document.getElementById('modal-url').textContent = e.url;
      document.getElementById('modal-url').href = e.url;
      document.getElementById('modal-size').textContent = \`~\${Math.round(e.sizeBytes/1024)} KB | MIME: \${e.mimeType}\`;
      document.getElementById('modal-date').textContent = new Date(e.createdAt).toLocaleString('pt-BR');

      const imgCont = document.getElementById('modal-image-container');
      const imgEl = document.getElementById('modal-image');
      const dlBtn = document.getElementById('modal-download-btn');
      if (e.contentType.includes('screenshot')) {
        imgCont.style.display = 'block';
        imgEl.src = '';
        imgEl.src = '/api/image?id=' + e.id;
        dlBtn.href = '/api/image?id=' + e.id;
        const cleanName = (e.title || 'screenshot').replace(/[^a-zA-Z0-9_-]/g, '_');
        const ext = (e.mimeType && e.mimeType.includes('jpeg')) ? '.jpg' : '.png';
        dlBtn.download = cleanName + '_' + e.id + ext;
      } else {
        imgCont.style.display = 'none';
      }

      currentModalText = e.payload || '';
      document.getElementById('modal-code').textContent = e.payload || '(sem payload textual)';
      document.getElementById('detail-modal').classList.add('active');
    } catch (err) {
      alert('Erro ao carregar detalhes: ' + err.message);
    }
  }

  function closeModal() {
    document.getElementById('detail-modal').classList.remove('active');
  }

  function copyModalContent() {
    if (!currentModalText) return;
    navigator.clipboard.writeText(currentModalText).then(() => {
      const b = document.getElementById('modal-copy-btn');
      b.textContent = '✔ Copiado!';
      setTimeout(() => b.textContent = '📋 Copiar', 1500);
    });
  }

  async function deleteEntry(id) {
    if (!confirm('Deseja excluir o registro #' + id + ' do cache e disco?')) return;
    try {
      await fetch('/api/delete?id=' + id, { method: 'POST' });
      loadAll();
    } catch (e) {
      alert('Erro: ' + e.message);
    }
  }

  async function cleanExpired() {
    try {
      const res = await fetch('/api/clean-expired', { method: 'POST' });
      const data = await res.json();
      alert('Limpeza concluída: ' + (data.cleaned || 0) + ' registros expirados (>48h) removidos.');
      loadAll();
    } catch (e) {
      alert('Erro: ' + e.message);
    }
  }

  async function clearAllCache() {
    if (!confirm('ATENÇÃO: Deseja apagar TODOS os registros de cache e arquivos de imagens em disco?')) return;
    try {
      const res = await fetch('/api/clear-all', { method: 'POST' });
      const data = await res.json();
      alert(\`Cache limpo: \${data.deletedEntries} registros e \${data.deletedFiles} imagens apagadas.\`);
      loadAll();
    } catch (e) {
      alert('Erro: ' + e.message);
    }
  }

  function escapeHtml(str) {
    return String(str || '').replace(/[&<>"']/g, m => ({
      '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;'
    })[m]);
  }

  function loadAll() {
    loadStats();
    loadEntries();
  }

  loadAll();
</script>

</body>
</html>
`;
}
