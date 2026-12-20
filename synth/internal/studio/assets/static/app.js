'use strict';

/* Synth Studio 原生离线面板：零依赖 Vanilla JS + 内联 SVG 图表。 */

const COLORS = ['#4f8cff', '#6c5ce7', '#00b894', '#fdcb6e', '#fd79a8', '#00cec9'];
const FAULTS = {
  latency: { label: '延迟注入', destructive: false },
  error: { label: '错误注入', destructive: false },
  timeout: { label: '超时注入', destructive: false },
  partition: { label: '网络分区', destructive: true },
  kill: { label: '进程终止', destructive: true },
};
const STATUS_LABELS = {
  pending: '待执行',
  running: '运行中',
  completed: '已完成',
  aborted: '已中止',
  failed: '失败',
  online: '在线',
  offline: '离线',
  leaving: '退出中',
  leader: '领导者',
  follower: '跟随者',
  candidate: '候选者',
  idle: '空闲',
  listening: '聆听',
  thinking: '思考',
  speaking: '播报',
  stopped: '已停止',
};
const CATEGORY_LABELS = {
  research: '研究',
  coding: '编码',
  analysis: '分析',
  chat: '对话',
  automation: '自动化',
};

let currentRefresh = null;
let demoSeen = false;

const panelRoot = document.getElementById('panel-root');
const errorBox = document.getElementById('global-error');
const demoBadge = document.getElementById('demo-badge');
const lastUpdated = document.getElementById('last-updated');

// 从模板中的真实 SVG 元素取命名空间：SVG 节点必须经 createElementNS 创建，
// 否则会落入 HTML 命名空间导致图形不渲染。此处不写命名空间字面量，
// 以保持内嵌资源零外链。
const SVG_NS = document.querySelector('svg').namespaceURI;

/* ---------- 基础工具 ---------- */

function h(tag, attrs, ...children) {
  const node = document.createElement(tag);
  for (const [key, value] of Object.entries(attrs || {})) {
    if (value === null || value === undefined || value === false) continue;
    if (key === 'class') node.className = value;
    else if (key === 'text') node.textContent = value;
    else if (key === 'value') node.value = value;
    else if (key === 'style') node.setAttribute('style', value);
    else if (key.startsWith('on') && typeof value === 'function') {
      node.addEventListener(key.slice(2), value);
    } else {
      node.setAttribute(key, value === true ? '' : String(value));
    }
  }
  for (const child of children.flat(Infinity)) {
    if (child === null || child === undefined || child === false) continue;
    node.append(child instanceof Node ? child : document.createTextNode(String(child)));
  }
  return node;
}

// svgEl 创建 SVG 命名空间元素；属性统一字符串化。
function svgEl(tag, attrs) {
  const node = document.createElementNS(SVG_NS, tag);
  for (const [key, value] of Object.entries(attrs || {})) {
    if (value === null || value === undefined) continue;
    node.setAttribute(key, String(value));
  }
  return node;
}

// svgText 创建 SVG 文本元素，内容走 textContent（避免标签注入）。
function svgText(x, y, content, attrs) {
  const node = svgEl('text', Object.assign({ x, y, fill: '#8b97b5' }, attrs || {}));
  node.textContent = content;
  return node;
}

function api(path, options) {
  return fetch(path, options || {}).then(async (res) => {
    if (res.headers.get('X-Data-Source') === 'demo') demoSeen = true;
    const text = await res.text();
    let data = null;
    if (text) {
      try {
        data = JSON.parse(text);
      } catch (_) {
        data = text;
      }
    }
    if (!res.ok) {
      const message = data && data.error ? data.error : 'HTTP ' + res.status;
      throw new Error(message);
    }
    return data;
  });
}

function postJSON(path, body) {
  return api(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body || {}),
  });
}

function showError(message, retry) {
  if (!errorBox) return;
  errorBox.replaceChildren(document.createTextNode(message));
  if (retry) {
    errorBox.append(' ', h('button', { type: 'button', class: 'small', onclick: retry }, '重试'));
  }
  errorBox.classList.remove('hidden');
}

function hideError() {
  if (errorBox) errorBox.classList.add('hidden');
}

function markUpdated() {
  if (lastUpdated) {
    lastUpdated.textContent = '上次刷新：' + new Date().toLocaleTimeString('zh-CN');
  }
}

function updateDemoBadge() {
  if (!demoBadge) return;
  demoBadge.classList.toggle('hidden', !demoSeen);
}

function badge(text, kind) {
  return h('span', { class: 'badge ' + (kind || '') }, text);
}

function statusBadge(status) {
  const kind = ['online', 'running', 'completed'].includes(status)
    ? 'ok'
    : ['offline', 'aborted', 'failed', 'stopped'].includes(status)
      ? 'bad'
      : 'warn';
  return badge(STATUS_LABELS[status] || status, kind);
}

function stat(label, value, hint) {
  return h(
    'div',
    { class: 'stat' },
    h('span', { class: 'label' }, label),
    h('span', { class: 'value' }, value),
    hint ? h('span', { class: 'hint' }, hint) : null,
  );
}

function table(headers, rows) {
  const head = h('thead', {}, h('tr', {}, headers.map((x) => h('th', {}, x))));
  const body = h(
    'tbody',
    {},
    rows.length
      ? rows.map((cells) => h('tr', {}, cells.map((cell) => h('td', {}, cell))))
      : h('tr', {}, h('td', { colspan: String(headers.length), class: 'empty' }, '暂无数据')),
  );
  return h('div', { class: 'table-wrap' }, h('table', {}, head, body));
}

function field(label, control) {
  return h('label', { class: 'field' }, h('span', { class: 'field-label' }, label), control);
}

function formatTime(value) {
  if (!value) return '-';
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? String(value) : date.toLocaleString('zh-CN');
}

function pct(score) {
  return Math.round((Number(score) || 0) * 100) + '%';
}

function clamp(value, min, max) {
  return Math.min(max, Math.max(min, value));
}

/* ---------- 内联 SVG 图表 ---------- */

function drawRadar(svg, capabilities) {
  const width = 640;
  const height = 400;
  const cx = width / 2;
  const cy = height / 2;
  const radius = 140;
  svg.setAttribute('viewBox', '0 0 ' + width + ' ' + height);
  svg.replaceChildren();

  if (!capabilities.length) {
    svg.append(svgText(320, 200, '暂无能力数据', { 'text-anchor': 'middle' }));
    return;
  }
  if (capabilities.length < 3) {
    svg.append(svgText(320, 200, '能力不足 3 项，改用条形视图', { 'text-anchor': 'middle' }));
    return;
  }

  const n = capabilities.length;
  const angle = (i) => -Math.PI / 2 + (i * 2 * Math.PI) / n;
  const pointAt = (i, ratio) => [
    cx + Math.cos(angle(i)) * radius * ratio,
    cy + Math.sin(angle(i)) * radius * ratio,
  ];
  const fmt = (p) => p[0].toFixed(1) + ',' + p[1].toFixed(1);

  for (let ring = 1; ring <= 4; ring++) {
    svg.append(
      svgEl('polygon', {
        points: capabilities.map((_, i) => fmt(pointAt(i, ring / 4))).join(' '),
        fill: 'none',
        stroke: '#2a3550',
        'stroke-width': 1,
      }),
    );
  }
  for (let i = 0; i < n; i++) {
    const end = pointAt(i, 1);
    svg.append(
      svgEl('line', {
        x1: cx,
        y1: cy,
        x2: end[0].toFixed(1),
        y2: end[1].toFixed(1),
        stroke: '#2a3550',
        'stroke-width': 1,
      }),
    );
  }

  const dataPoints = capabilities.map((cap, i) => pointAt(i, clamp(Number(cap.score) || 0, 0, 1)));
  svg.append(
    svgEl('polygon', {
      points: dataPoints.map(fmt).join(' '),
      fill: 'rgba(79,140,255,0.22)',
      stroke: '#4f8cff',
      'stroke-width': 2,
    }),
  );
  dataPoints.forEach((p) => {
    svg.append(svgEl('circle', { cx: p[0].toFixed(1), cy: p[1].toFixed(1), r: 3.5, fill: '#9dc0ff' }));
  });
}

function drawGrowth(svg, history) {
  const width = 640;
  const height = 400;
  const pad = { left: 46, right: 18, top: 20, bottom: 34 };
  svg.setAttribute('viewBox', '0 0 ' + width + ' ' + height);
  svg.replaceChildren();

  const series = (history || []).filter((item) => item && Array.isArray(item.history) && item.history.length);
  if (!series.length) {
    svg.append(svgText(320, 200, '暂无趋势数据', { 'text-anchor': 'middle' }));
    return;
  }

  const innerW = width - pad.left - pad.right;
  const innerH = height - pad.top - pad.bottom;
  const yOf = (score) => pad.top + (1 - clamp(Number(score) || 0, 0, 1)) * innerH;

  for (let i = 0; i <= 4; i++) {
    const value = i / 4;
    const y = yOf(value);
    svg.append(
      svgEl('line', {
        x1: pad.left,
        y1: y.toFixed(1),
        x2: width - pad.right,
        y2: y.toFixed(1),
        stroke: '#2a3550',
        'stroke-width': 1,
      }),
    );
    svg.append(svgText(pad.left - 8, y + 4, Math.round(value * 100) + '%', {
      'text-anchor': 'end',
      'font-size': 11,
    }));
  }

  series.forEach((item, index) => {
    const points = item.history.map((point, i) => {
      const x = pad.left + (item.history.length === 1 ? 0 : (i / (item.history.length - 1)) * innerW);
      return [x, yOf(point.score)];
    });
    const path = points
      .map((p, i) => (i === 0 ? 'M' : 'L') + p[0].toFixed(1) + ' ' + p[1].toFixed(1))
      .join(' ');
    const color = COLORS[index % COLORS.length];
    svg.append(svgEl('path', { d: path, fill: 'none', stroke: color, 'stroke-width': 2.2 }));
    points.forEach((p) => {
      svg.append(svgEl('circle', { cx: p[0].toFixed(1), cy: p[1].toFixed(1), r: 2.6, fill: color }));
    });
  });
}

function sparkline(points) {
  if (!points || points.length < 2) return null;
  const width = 130;
  const height = 32;
  const pad = 2;
  const values = points.map((p) => Number(p.score) || 0);
  const min = Math.min(...values);
  const max = Math.max(...values);
  const range = max - min || 1;
  const step = (width - pad * 2) / (values.length - 1);
  const coords = values.map((value, i) => [
    pad + i * step,
    height - pad - ((value - min) / range) * (height - pad * 2),
  ]);
  const line = coords.map((p) => p[0].toFixed(1) + ',' + p[1].toFixed(1)).join(' ');
  const up = values[values.length - 1] >= values[0];
  const color = up ? '#27ae60' : '#e74c3c';
  const svg = svgEl('svg', {
    viewBox: '0 0 ' + width + ' ' + height,
    role: 'img',
    'aria-label': up ? '能力趋势上升' : '能力趋势下降',
  });
  svg.append(
    svgEl('polyline', {
      points: line,
      fill: 'none',
      stroke: color,
      'stroke-width': 1.5,
      'stroke-linecap': 'round',
      'stroke-linejoin': 'round',
    }),
  );
  return svg;
}

function legend(items) {
  return items.map((item) =>
    h('span', {}, h('span', { class: 'swatch', style: 'background:' + item.color }), item.label),
  );
}

/* ---------- 概览 ---------- */

async function renderOverview(root) {
  const [cluster, stats, capabilities, experiments] = await Promise.all([
    api('/api/v1/cluster/status'),
    api('/api/v1/learning/stats'),
    api('/api/v1/learning/capabilities'),
    api('/api/v1/chaos/experiments'),
  ]);

  const nodes = cluster.nodes || [];
  const online = nodes.filter((node) => node.status === 'online').length;
  const caps = capabilities || [];
  const pulse = caps.length
    ? clamp(caps.reduce((sum, cap) => sum + (Number(cap.score) || 0), 0) / caps.length, 0.15, 0.95)
    : 0.5;
  const recent = experiments.slice(-5).reverse();

  root.replaceChildren(
    h(
      'section',
      { class: 'hero-card' },
      h('div', { class: 'pulse-ring' }, Math.round(pulse * 100) + '%'),
      h(
        'div',
        {},
        h('h2', {}, 'Synth 原初体脉搏'),
        h(
          'p',
          {},
          online + '/' + nodes.length + ' 节点在线 · 能力脉搏 ' + Math.round(pulse * 100) +
            '% · 知识库存量 ' + (stats.totalKnowledgeItems || 0),
        ),
      ),
    ),
    h(
      'div',
      { class: 'stat-grid' },
      stat('在线节点', online + '/' + nodes.length),
      stat('蒸馏知识', stats.totalDistilled || 0),
      stat('知识条目', stats.totalKnowledgeItems || 0, '学习库存量'),
      stat('能力域', caps.length, '已学习领域'),
    ),
    h(
      'section',
      { class: 'card' },
      h('h3', {}, '近期实验'),
      recent.length
        ? table(
            ['实验', '状态', '假设验证', '开始时间'],
            recent.map((item) => [
              item.experiment.name,
              statusBadge(item.experiment.status),
              item.experiment.hypothesisValidated ? '已验证' : '未验证',
              formatTime(item.startTime),
            ]),
          )
        : h('p', { class: 'empty' }, '暂无实验记录'),
    ),
  );
}

/* ---------- 混沌实验 ---------- */

async function renderChaos(root) {
  const experiments = await api('/api/v1/chaos/experiments');
  const nameInput = h('input', { placeholder: '例如：P99 延迟压测', required: 'required' });
  const hypothesisInput = h('input', { placeholder: '预期行为（可选）' });
  const faultSelect = h(
    'select',
    {},
    Object.entries(FAULTS).map(([value, meta]) => h('option', { value }, meta.label)),
  );
  const form = h(
    'form',
    { class: 'form-row' },
    field('实验名称', nameInput),
    field('假设', hypothesisInput),
    field('故障类型', faultSelect),
    h('div', { class: 'form-actions' }, h('button', { type: 'submit', class: 'primary' }, '提交实验')),
  );

  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    const draft = {
      name: nameInput.value.trim(),
      hypothesis: hypothesisInput.value.trim(),
      faultType: faultSelect.value,
    };
    if (!draft.name) {
      showError('实验名称不能为空');
      return;
    }
    if (FAULTS[draft.faultType].destructive && !window.confirm('「' + FAULTS[draft.faultType].label + '」属破坏性故障，确认提交？')) {
      return;
    }
    try {
      await postJSON('/api/v1/chaos/experiments', draft);
      await currentRefresh();
    } catch (err) {
      showError('提交失败：' + err.message, currentRefresh);
    }
  });

  const abort = async (name) => {
    if (!window.confirm('确认中止实验「' + name + '」？')) return;
    try {
      await postJSON('/api/v1/chaos/experiments/abort', { name: name });
      await currentRefresh();
    } catch (err) {
      showError('中止失败：' + err.message, currentRefresh);
    }
  };

  const rows = experiments
    .slice()
    .reverse()
    .map((item) => {
      const exp = item.experiment;
      const canAbort = exp.status === 'running' || exp.status === 'pending';
      return [
        exp.name,
        statusBadge(exp.status),
        (exp.faults || []).map((fault) => (FAULTS[fault.type] ? FAULTS[fault.type].label : fault.type)).join('、') || '-',
        exp.hypothesisValidated ? '已验证' : '未验证',
        formatTime(item.startTime),
        canAbort
          ? h('button', { type: 'button', class: 'small danger', onclick: () => abort(exp.name) }, '中止')
          : '-',
      ];
    });

  root.replaceChildren(
    h('section', { class: 'card' }, h('h3', {}, '新建实验'), form),
    h('section', { class: 'card' }, h('h3', {}, '实验历史'), table(['实验', '状态', '故障', '假设验证', '开始时间', '操作'], rows)),
  );
}

/* ---------- 集群 ---------- */

async function renderCluster(root) {
  const cluster = await api('/api/v1/cluster/status');
  const nodes = cluster.nodes || [];
  const online = nodes.filter((node) => node.status === 'online');
  const degraded = nodes.filter((node) => node.status !== 'online');
  const totalShards = cluster.totalShards || 0;

  const rows = nodes.map((node) => [
    h('span', { class: 'node-id' }, node.id) ,
    node.address || '-',
    STATUS_LABELS[node.role] || node.role,
    statusBadge(node.status),
    (node.capabilities || []).join('、') || '-',
    formatTime(node.lastSeen),
    String(node.shards || 0),
  ]);

  const shardNodes = online.filter((node) => (node.shards || 0) > 0);
  const shardBar = totalShards
    ? h(
        'div',
        { class: 'shard-bar', role: 'img', 'aria-label': '分片分布' },
        shardNodes.length
          ? shardNodes.map((node, index) =>
              h(
                'div',
                {
                  class: 'shard-segment',
                  style:
                    'flex:' + node.shards + ' ' + node.shards + ' auto;background:var(--shard-' +
                    (index % 6) + ')',
                  title: node.id + '：' + node.shards + '/' + totalShards + ' 片',
                },
                node.id,
              ),
            )
          : h('div', { class: 'shard-segment', style: 'flex:1;background:var(--bg-elevated)' }, '暂无在线节点'),
      )
    : h('p', { class: 'empty' }, '暂无分片数据');

  root.replaceChildren(
    degraded.length
      ? h(
          'div',
          { class: 'alert alert-error', role: 'alert' },
          degraded.length + ' 个节点状态异常（' + degraded.map((node) => node.id).join('、') + '），请检查节点进程与网络。',
        )
      : null,
    h(
      'div',
      { class: 'stat-grid' },
      stat('节点数', online.length + '/' + nodes.length),
      stat('领导者', cluster.leaderId || '选举中'),
      stat('哈希环', (cluster.hashRingSize || 0) + ' 个虚拟节点'),
      stat('分片数', totalShards),
    ),
    h('section', { class: 'card' }, h('h3', {}, '节点拓扑'), table(['节点 ID', '地址', '角色', '状态', '能力', '最后心跳', '分片'], rows)),
    h('section', { class: 'card' }, h('h3', {}, '分片分布（共 ' + totalShards + ' 片）'), shardBar),
  );
}

/* ---------- 学习 ---------- */

function capabilityCard(cap, historyMap) {
  const score = Number(cap.score) || 0;
  const level = score < 0.5 ? 'weak' : score < 0.8 ? 'medium' : 'strong';
  const trend = historyMap[cap.name];
  return h(
    'div',
    { class: 'capability-item' },
    h(
      'div',
      { class: 'cap-header' },
      h('span', { class: 'cap-name' }, cap.name),
      h('span', { class: 'cap-score ' + level }, pct(score)),
    ),
    h('div', { class: 'progress-bar' }, h('div', { class: 'progress-fill', style: 'width:' + score * 100 + '%' })),
    h('div', { class: 'cap-meta' }, '测试 ' + (cap.timesTested || 0) + ' 次 · 通过 ' + (cap.timesPassed || 0) + ' 次'),
    trend && trend.length >= 2
      ? h('div', { class: 'cap-trend' }, sparkline(trend), '近 ' + trend.length + ' 次评估趋势')
      : null,
  );
}

async function renderLearning(root) {
  const [stats, capabilities, pipeline, history] = await Promise.all([
    api('/api/v1/learning/stats'),
    api('/api/v1/learning/capabilities'),
    api('/api/v1/learning/pipeline/stats'),
    api('/api/v1/learning/capability-history'),
  ]);
  const caps = capabilities || [];
  const historyMap = {};
  for (const item of history || []) {
    if (item && item.name && Array.isArray(item.history)) historyMap[item.name] = item.history;
  }

  const radarSvg = svgEl('svg', { viewBox: '0 0 640 400', role: 'img', 'aria-label': '能力雷达图' });
  const growthSvg = svgEl('svg', { viewBox: '0 0 640 400', role: 'img', 'aria-label': '能力成长曲线' });
  drawRadar(radarSvg, caps);
  drawGrowth(growthSvg, history || []);

  root.replaceChildren(
    h(
      'div',
      { class: 'stat-grid' },
      stat('处理交互', stats.totalInteractions || 0),
      stat('蒸馏知识', stats.totalDistilled || 0),
      stat('知识库存量', stats.totalKnowledgeItems || 0),
      stat('管道处理量', pipeline.totalProcessed || 0, '上次处理 ' + formatTime(pipeline.lastProcessTime)),
    ),
    h(
      'div',
      { class: 'chart-grid' },
      h(
        'section',
        { class: 'chart-card' },
        h('h3', {}, '能力雷达'),
        radarSvg,
        h('div', { class: 'chart-legend' }, legend(caps.map((cap, i) => ({
          color: COLORS[i % COLORS.length],
          label: cap.name + ' ' + pct(cap.score),
        })))),
      ),
      h(
        'section',
        { class: 'chart-card' },
        h('h3', {}, '成长曲线'),
        growthSvg,
        h('div', { class: 'chart-legend' }, legend((history || []).map((item, i) => ({
          color: COLORS[i % COLORS.length],
          label: item.name,
        })))),
      ),
    ),
    h(
      'section',
      { class: 'chart-card' },
      h('h3', {}, '能力详情'),
      h('p', { class: 'card-sub' }, '蒸馏管道：事实写入 ' + (pipeline.totalFactsWritten || 0) + ' · 模式写入 ' +
        (pipeline.totalPatternsWritten || 0) + ' · RAG 查询 ' + (pipeline.totalRAGQueries || 0)),
      caps.length
        ? h('div', { class: 'capability-list' }, caps.map((cap) => capabilityCard(cap, historyMap)))
        : h('p', { class: 'empty' }, '暂无能力数据'),
    ),
  );
}

/* ---------- 市场 ---------- */

async function renderMarketplace(root) {
  const params = new URLSearchParams(window.location.search);
  let query = params.get('q') || '';
  let category = params.get('category') || '';

  const queryInput = h('input', { placeholder: '搜索模板...', value: query });
  const categorySelect = h(
    'select',
    {},
    h('option', { value: '' }, '全部分类'),
    ['research', 'coding', 'analysis', 'chat', 'automation'].map((value) =>
      h('option', { value }, CATEGORY_LABELS[value] || value),
    ),
  );
  categorySelect.value = category;
  const templateBox = h('div', { class: 'template-grid' });
  const deploymentBox = h('div', {});

  const syncURL = () => {
    const next = new URLSearchParams();
    if (query) next.set('q', query);
    if (category) next.set('category', category);
    const suffix = next.toString();
    window.history.replaceState(null, '', suffix ? '?' + suffix : window.location.pathname);
  };

  const loadTemplates = async () => {
    const search = new URLSearchParams();
    if (query) search.set('q', query);
    if (category) search.set('category', category);
    templateBox.replaceChildren(h('p', { class: 'empty' }, '加载中...'));
    const items = await api('/api/v1/marketplace/templates?' + search.toString());
    if (!items.length) {
      templateBox.replaceChildren(h('p', { class: 'empty' }, '没有匹配的模板'));
      return;
    }
    templateBox.replaceChildren(
      ...items.map((template) =>
        h(
          'article',
          { class: 'template-card' },
          h('h4', {}, template.name),
          h('p', { class: 'template-desc' }, template.description || ''),
          h(
            'div',
            { class: 'template-meta' },
            badge(template.category || '未分类'),
            h('span', {}, 'v' + (template.version || '-')),
            h('span', {}, '评分 ' + (template.rating || 0)),
            h('span', {}, '下载 ' + (template.downloads || 0)),
          ),
          h('div', {}, (template.tags || []).map((tag) => h('span', { class: 'tag' }, tag))),
          h(
            'div',
            { class: 'form-actions' },
            h(
              'button',
              {
                type: 'button',
                class: 'primary small',
                onclick: async () => {
                  if (!window.confirm('部署模板「' + template.name + '」？')) return;
                  try {
                    await postJSON('/api/v1/marketplace/deploy', { template_id: template.id });
                    await loadDeployments();
                  } catch (err) {
                    showError('部署失败：' + err.message, currentRefresh);
                  }
                },
              },
              '部署',
            ),
          ),
        ),
      ),
    );
  };

  const loadDeployments = async () => {
    const items = await api('/api/v1/marketplace/deployments');
    if (!items.length) {
      deploymentBox.replaceChildren(h('p', { class: 'empty' }, '暂无已部署 Agent'));
      return;
    }
    deploymentBox.replaceChildren(
      table(
        ['名称', '模板', '版本', '状态', '部署时间', '操作'],
        items.map((dep) => [
          dep.name || dep.id,
          dep.templateId || '-',
          dep.version || '-',
          statusBadge(dep.status),
          formatTime(dep.deployedAt),
          h(
            'div',
            { class: 'form-actions' },
            h(
              'button',
              {
                type: 'button',
                class: 'small',
                onclick: async () => {
                  const action = dep.status === 'running' ? 'stop' : 'start';
                  if (action === 'stop' && !window.confirm('停止「' + (dep.name || dep.id) + '」？')) return;
                  try {
                    await api('/api/v1/marketplace/deployments/' + encodeURIComponent(dep.id) + '/' + action, { method: 'POST' });
                    await loadDeployments();
                  } catch (err) {
                    showError((action === 'stop' ? '停止' : '启动') + '失败：' + err.message, currentRefresh);
                  }
                },
              },
              dep.status === 'running' ? '停止' : '启动',
            ),
          ),
        ]),
      ),
    );
  };

  let debounce = null;
  queryInput.addEventListener('input', () => {
    window.clearTimeout(debounce);
    debounce = window.setTimeout(async () => {
      query = queryInput.value.trim();
      syncURL();
      await loadTemplates();
    }, 300);
  });
  categorySelect.addEventListener('change', async () => {
    category = categorySelect.value;
    syncURL();
    await loadTemplates();
  });

  root.replaceChildren(
    h(
      'section',
      { class: 'card' },
      h('h3', {}, 'Agent 模板市场'),
      h('div', { class: 'search-bar' }, queryInput, categorySelect, h('button', { type: 'button', onclick: loadTemplates }, '搜索')),
      templateBox,
    ),
    h('section', { class: 'card' }, h('h3', {}, '已部署 Agent'), deploymentBox),
  );

  await Promise.all([loadTemplates(), loadDeployments()]);
}

/* ---------- 自治 ---------- */

async function renderAutonomy(root) {
  const [goals, alerts] = await Promise.all([
    api('/api/v1/autonomy/goals'),
    api('/api/v1/autonomy/alerts'),
  ]);

  const goalRows = goals.map((goal) => [
    h('span', { class: 'node-id' }, goal.id),
    goal.description || '-',
    statusBadge(goal.state),
    String(goal.priority || 0),
    h(
      'span',
      {},
      h('span', { class: 'progress-inline' }, h('span', {
        class: 'progress-fill',
        style: 'display:block;height:100%;width:' + clamp(Number(goal.progress) || 0, 0, 1) * 100 + '%',
      })),
      pct(goal.progress),
    ),
    String(goal.retryCount || 0),
    h(
      'button',
      {
        type: 'button',
        class: 'small',
        onclick: async () => {
          try {
            await api('/api/v1/autonomy/goals/' + encodeURIComponent(goal.id) + '/resume', { method: 'POST' });
            await currentRefresh();
          } catch (err) {
            showError('恢复失败：' + err.message, currentRefresh);
          }
        },
      },
      '恢复',
    ),
  ]);

  const alertBox = alerts.length
    ? h(
        'div',
        { class: 'alert-list' },
        alerts.map((alert) =>
          h(
            'div',
            { class: 'alert-item' + (String(alert.level).toLowerCase() === 'error' ? ' error' : '') },
            h('div', {}, alert.message || '-'),
            h('div', { class: 'meta' }, (alert.level || 'info') + ' · 目标 ' + (alert.goalId || '-') + ' · ' + formatTime(alert.timestamp)),
          ),
        ),
      )
    : h('p', { class: 'empty' }, '暂无告警');

  root.replaceChildren(
    h('section', { class: 'card' }, h('h3', {}, '自治目标'), table(['目标 ID', '描述', '状态', '优先级', '进度', '重试', '操作'], goalRows)),
    h('section', { class: 'card' }, h('h3', {}, '最近告警'), alertBox),
  );
}

/* ---------- 技能库 ---------- */

async function renderSkills(root) {
  const skills = await api('/api/v1/skills');
  const rows = skills.map((skill) => [
    h('span', { class: 'node-id' }, skill.id),
    skill.name || '-',
    skill.version || '-',
    statusBadge(skill.status),
    pct(skill.successRate),
    String(skill.usageCount || 0),
    h('div', {}, (skill.tags || []).map((tag) => h('span', { class: 'tag' }, tag))),
    h(
      'div',
      { class: 'form-actions' },
      h(
        'button',
        {
          type: 'button',
          class: 'small',
          onclick: async () => {
            try {
              await api('/api/v1/skills/' + encodeURIComponent(skill.id) + '/verify', { method: 'POST' });
              await currentRefresh();
            } catch (err) {
              showError('校验失败：' + err.message, currentRefresh);
            }
          },
        },
        '校验',
      ),
      h(
        'button',
        {
          type: 'button',
          class: 'small danger',
          onclick: async () => {
            if (!window.confirm('弃用技能「' + (skill.name || skill.id) + '」？')) return;
            try {
              await api('/api/v1/skills/' + encodeURIComponent(skill.id) + '/deprecate', { method: 'POST' });
              await currentRefresh();
            } catch (err) {
              showError('弃用失败：' + err.message, currentRefresh);
            }
          },
        },
        '弃用',
      ),
    ),
  ]);

  root.replaceChildren(
    h('section', { class: 'card' }, h('h3', {}, '演化技能'), table(['ID', '名称', '版本', '状态', '成功率', '使用次数', '标签', '操作'], rows)),
  );
}

/* ---------- A2A 互通 ---------- */

async function renderA2A(root) {
  const status = await api('/api/v1/a2a/interop/status');
  const ioModes = status.ioModes || {};
  const sample = [
    '# 获取 Agent Card',
    'curl "$A2A_BASE' + (status.agentCardUrl || '/.well-known/agent.json') + '"',
    '',
    '# 发送任务（JSON-RPC）',
    'curl -X POST "$A2A_BASE/a2a/v1" \\',
    '  -H "Content-Type: application/json" \\',
    "  -d '{\"jsonrpc\":\"2.0\",\"method\":\"tasks/send\",\"id\":1,",
    '       "params":{"message":{"role":"user","parts":[{"type":"text","text":"hello"}]}}}',
    '',
    '# 查询任务状态',
    'curl -X POST "$A2A_BASE/a2a/v1" \\',
    "  -d '{\"jsonrpc\":\"2.0\",\"method\":\"tasks/get\",\"id\":2,",
    '       "params":{"taskId":"task-xxx"}}\'',
  ].join('\n');

  root.replaceChildren(
    h(
      'section',
      { class: 'card' },
      h('h3', {}, '兼容性状态'),
      h(
        'dl',
        {},
        h('dt', {}, '模式'),
        h('dd', {}, status.mode || '-'),
        h('dt', {}, 'Agent Card'),
        h('dd', {}, status.agentCardExposed ? '已暴露：' + (status.agentCardUrl || '-') : '未暴露'),
        h('dt', {}, '支持方法'),
        h('dd', {}, (status.supportedMethods || []).join('、') || '-'),
        h('dt', {}, '输入模式'),
        h('dd', {}, (ioModes.input || []).join('、') || '-'),
        h('dt', {}, '输出模式'),
        h('dd', {}, (ioModes.output || []).join('、') || '-'),
      ),
    ),
    h('section', { class: 'card' }, h('h3', {}, '生态客户端接入示例'), h('pre', {}, sample)),
  );
}

/* ---------- 实时控制台 ---------- */

async function renderRealtime(root) {
  const [sessions, events] = await Promise.all([
    api('/api/v1/realtime/sessions'),
    api('/api/v1/realtime/events?limit=50'),
  ]);

  const sessionRows = sessions.length
    ? sessions.map((session) =>
        h(
          'div',
          { class: 'session-row' },
          h(
            'div',
            { class: 'session-meta' },
            statusBadge(session.state),
            h('span', { class: 'node-id' }, session.id),
            h('span', { class: 'cap-meta' }, formatTime(session.createdAt)),
          ),
          session.state === 'speaking'
            ? h(
                'button',
                {
                  type: 'button',
                  class: 'danger small',
                  onclick: async () => {
                    try {
                      await api('/api/v1/realtime/sessions/' + encodeURIComponent(session.id) + '/barge-in', { method: 'POST' });
                      await currentRefresh();
                    } catch (err) {
                      showError('打断失败：' + err.message, currentRefresh);
                    }
                  },
                },
                '打断',
              )
            : null,
        ),
      )
    : [h('p', { class: 'empty' }, '暂无活跃会话')];

  const eventBox = h(
    'div',
    { class: 'event-stream' },
    events.length
      ? events.map((event) =>
          h(
            'div',
            { class: 'event-line' },
            h('span', { class: 'ts' }, formatTime(event.timestamp) + ' '),
            h('span', { class: 'type' }, '[' + (event.type || 'event') + '] '),
            event.sessionId || '-',
          ),
        )
      : h('p', { class: 'empty' }, '暂无实时事件'),
  );

  root.replaceChildren(
    h(
      'div',
      { class: 'realtime-grid' },
      h('section', { class: 'card' }, h('h3', {}, '活跃会话（' + sessions.length + '）'), sessionRows),
      h('section', { class: 'card' }, h('h3', {}, '事件流'), eventBox),
    ),
  );
}

/* ---------- 只读运行时（Turn 时间线 / 工具调用 / Token 成本） ---------- */

const EVENT_LABELS = {
  'turn.start': '轮次开始',
  'turn.end': '轮次结束',
  'llm.call': '模型调用',
  'llm.response': '模型响应',
  'tool.call': '工具调用',
  'tool.result': '工具结果',
  'agent.start': 'Agent 启动',
  'agent.stop': 'Agent 停止',
  'agent.error': 'Agent 错误',
  'agent.panic': 'Agent 异常',
};

function eventLabel(kind) {
  return EVENT_LABELS[kind] || kind || '-';
}

function eventKindClass(kind) {
  if (!kind) return '';
  if (kind.indexOf('tool') === 0) return 'kind-tool';
  if (kind.indexOf('llm') === 0) return 'kind-llm';
  if (kind.indexOf('turn') === 0) return 'kind-turn';
  return '';
}

function durationText(ms) {
  const value = Number(ms) || 0;
  return value > 0 ? value + ' ms' : '—';
}

// sourceLine 统一标注面板数据来源；未接入时显示空态提示。
function sourceLine(source, note) {
  if (!source || source === 'unavailable') {
    return h('p', { class: 'empty' }, note || '数据源未接入');
  }
  return h('p', { class: 'card-sub' }, '数据来源：' + source);
}

// drawToolDurations 工具耗时条形图（SVG 节点一律经 createElementNS 创建）。
function drawToolDurations(svg, items) {
  const width = 640;
  const height = 60 + Math.max(1, items.length) * 26;
  const pad = { left: 140, right: 70, top: 18 };
  svg.setAttribute('viewBox', '0 0 ' + width + ' ' + height);
  svg.replaceChildren();
  const max = items.reduce((m, item) => Math.max(m, Number(item.durationMs) || 0), 0);
  if (!items.length || max <= 0) {
    svg.append(svgText(width / 2, 40, '暂无耗时数据', { 'text-anchor': 'middle' }));
    return;
  }
  const innerW = width - pad.left - pad.right;
  items.forEach((item, index) => {
    const y = pad.top + index * 26;
    const barW = Math.max(2, ((Number(item.durationMs) || 0) / max) * innerW);
    svg.append(svgText(pad.left - 8, y + 12, item.tool || '-', { 'text-anchor': 'end', 'font-size': 12 }));
    svg.append(
      svgEl('rect', { x: pad.left, y: y + 2, width: barW.toFixed(1), height: 14, rx: 3, fill: '#4f8cff' }),
    );
    svg.append(svgText(pad.left + barW + 6, y + 13, (Number(item.durationMs) || 0) + ' ms', { 'font-size': 11 }));
  });
}

function timelineList(events) {
  if (!events.length) return h('p', { class: 'empty' }, '暂无事件');
  return h(
    'ol',
    { class: 'timeline' },
    events.map((ev) =>
      h(
        'li',
        { class: 'timeline-item ' + eventKindClass(ev.kind) },
        h('span', { class: 'timeline-dot' }),
        h(
          'span',
          { class: 'timeline-body' },
          h(
            'span',
            { class: 'timeline-head' },
            badge(eventLabel(ev.kind)),
            ev.turn ? h('span', { class: 'cap-meta' }, '第 ' + ev.turn + ' 轮') : null,
            ev.tool ? h('span', { class: 'node-id' }, ev.tool) : null,
            h('span', { class: 'cap-meta' }, durationText(ev.durationMs)),
          ),
          ev.detail ? h('code', { class: 'args' }, ev.detail) : null,
          h('span', { class: 'cap-meta' }, formatTime(ev.at)),
        ),
      ),
    ),
  );
}

async function renderRuntime(root) {
  const [timeline, tools, tokens] = await Promise.all([
    api('/api/v1/runtime/turns'),
    api('/api/v1/runtime/tools'),
    api('/api/v1/runtime/tokens'),
  ]);

  const runs = timeline.runs || [];
  const items = tools.items || [];
  const models = tokens.models || [];
  const recent = tokens.recent || [];
  const totalTurns = runs.reduce((sum, run) => sum + (Number(run.turns) || 0), 0);

  const chartSvg = svgEl('svg', { viewBox: '0 0 640 120', role: 'img', 'aria-label': '工具耗时' });
  drawToolDurations(chartSvg, items);

  const runCards = runs.length
    ? runs.map((run) =>
        h(
          'section',
          { class: 'card' },
          h(
            'div',
            { class: 'timeline-head' },
            h('h3', {}, run.requestId ? 'Run ' + (run.runId || '-') : 'Agent ' + (run.agent || run.runId || '-')),
            badge('Agent ' + (run.agent || '-'), 'ok'),
            run.requestId ? badge('请求 ' + run.requestId) : null,
            h('span', { class: 'cap-meta' }, '轮次 ' + (run.turns || 0) + ' · 更新于 ' + formatTime(run.updatedAt)),
          ),
          timelineList(run.events || []),
        ),
      )
    : [h('p', { class: 'empty' }, timeline.source === 'unavailable' ? timeline.note || '数据源未接入' : '暂无 turn 事件')];

  const toolRows = items.map((item) => [
    h('span', { class: 'node-id' }, item.tool || '-'),
    String(item.turn || 0),
    item.args ? h('code', { class: 'args' }, item.args) : h('span', { class: 'cap-meta' }, '事件未记录参数'),
    durationText(item.durationMs),
    badge(
      item.status === 'ok' ? '成功' : item.status === 'running' ? '运行中' : item.status === 'error' ? '失败' : item.status || '-',
      item.status === 'ok' ? 'ok' : item.status === 'error' ? 'bad' : 'warn',
    ),
  ]);

  const modelRows = models.map((model) => [
    model.model || '-',
    String(model.calls || 0),
    String(model.tokens || 0),
    '$' + Number(model.costUsd || 0).toFixed(4),
  ]);
  const recentRows = recent.map((call) => [
    call.model || '-',
    call.agent || '-',
    call.sessionId || '-',
    String(call.totalTokens || 0),
    '$' + Number(call.costUsd || 0).toFixed(4),
    formatTime(call.at),
  ]);

  root.replaceChildren(
    h(
      'div',
      { class: 'stat-grid' },
      stat('Run 数', runs.length, timeline.source === 'unavailable' ? '数据源未接入' : '事件总线聚合'),
      stat('Turn 总数', totalTurns),
      stat('工具调用', items.length),
      stat('Token 总量', tokens.totalTokens || 0),
      stat('累计成本', '$' + Number(tokens.totalCostUsd || 0).toFixed(4)),
    ),
    h(
      'section',
      { class: 'card' },
      h('h3', {}, 'ReAct Turn 时间线'),
      sourceLine(timeline.source, timeline.note),
      h('div', {}, runCards),
    ),
    h(
      'section',
      { class: 'card' },
      h('h3', {}, '工具入参与耗时'),
      sourceLine(tools.source, tools.note),
      h('p', { class: 'card-sub' }, '参数取自事件 payload；真实 ReAct 事件当前不携带工具入参，此时显示「事件未记录参数」，不做补写。敏感键值脱敏为 *** 并截断；耗时取 tool.call → 结果/失败事件的时间差。'),
      chartSvg,
      items.length
        ? table(['工具', '轮次', '参数（脱敏）', '耗时', '状态'], toolRows)
        : h('p', { class: 'empty' }, tools.source === 'unavailable' ? tools.note || '数据源未接入' : '暂无工具调用'),
    ),
    h(
      'section',
      { class: 'card' },
      h('h3', {}, 'Token / 成本'),
      sourceLine(tokens.source, tokens.note),
      h(
        'div',
        { class: 'stat-grid' },
        stat('调用次数', tokens.calls || 0),
        stat('Prompt Token', tokens.promptTokens || 0),
        stat('Completion Token', tokens.completionTokens || 0),
      ),
      models.length
        ? table(['模型', '调用', 'Token', '成本 USD'], modelRows)
        : h('p', { class: 'empty' }, tokens.source === 'unavailable' ? tokens.note || '数据源未接入' : '暂无 token 记录'),
      recentRows.length ? h('h4', {}, '最近调用') : null,
      recentRows.length ? table(['模型', 'Agent', 'Session', 'Token', '成本 USD', '时间'], recentRows) : null,
    ),
  );
}

/* ---------- WASM 验签状态 ---------- */

async function renderWasmSigning(root) {
  const data = await api('/api/v1/wasm/signatures');
  const items = data.items || [];
  const registered = items.filter((item) => item.registered).length;
  const rows = items.map((item) => [
    h('span', { class: 'node-id' }, item.toolName || item.toolId || '-'),
    item.stage || '-',
    h('code', { class: 'args' }, item.algorithm || '—'),
    badge(item.registered ? '已验签' : '未验签', item.registered ? 'ok' : 'warn'),
    h('code', { class: 'args' }, item.keyFingerprint || '—'),
    h('code', { class: 'args' }, item.artifactSha ? item.artifactSha.slice(0, 16) : '—'),
    formatTime(item.registeredAt),
  ]);

  root.replaceChildren(
    h(
      'div',
      { class: 'stat-grid' },
      stat('已验签工具', registered, items.length + ' 条注册记录'),
      stat('指纹口径', 'SHA-256 前 4 字节'),
      stat('数据来源', data.source === 'unavailable' ? '未接入' : data.source),
    ),
    h(
      'section',
      { class: 'card' },
      h('h3', {}, 'WASM 工具签名状态'),
      sourceLine(data.source, data.note),
      h('p', { class: 'card-sub' }, '只列出生命周期注册表中 signed_registered（签名验证通过并注册）的候选。算法与公钥指纹由注册表保存的公钥材料解析（PKIX PEM 或 base64 原始公钥）；无法解析时显示「—」，不做推断。'),
      items.length
        ? table(['工具', '阶段', '算法', '验签', '公钥指纹', '工件 SHA', '注册时间'], rows)
        : data.source === 'unavailable'
          ? null
          : h('p', { class: 'empty' }, '暂无已验签工具'),
    ),
  );
}

/* ---------- Checkpoint 回放（只读） ---------- */

function checkpointStepItem(step) {
  return h(
    'li',
    { class: 'timeline-item' },
    h('span', { class: 'timeline-dot' }),
    h(
      'span',
      { class: 'timeline-body' },
      h(
        'span',
        { class: 'timeline-head' },
        badge(step.role || 'step'),
        step.tool ? h('span', { class: 'node-id' }, step.tool) : null,
        step.argsMasked ? h('span', { class: 'cap-meta' }, '参数已脱敏截断') : null,
      ),
      step.content ? h('p', {}, step.content) : null,
      step.args ? h('code', { class: 'args' }, step.args) : null,
    ),
  );
}

function renderCheckpointDetail(detail) {
  return h(
    'div',
    {},
    h(
      'div',
      { class: 'stat-grid' },
      stat('Agent', detail.agentId || '-'),
      stat('状态', detail.status || '-'),
      stat('轮次', detail.turnCount || 0),
      stat('总耗时', detail.duration || '—'),
      stat('LLM 延迟', detail.llmLatency || '—'),
      stat('工具延迟', detail.toolLatency || '—'),
    ),
    h('p', { class: 'card-sub' }, '只读快照 · 保存于 ' + formatTime(detail.savedAt)),
    detail.planCompleted && detail.planCompleted.length
      ? h('p', { class: 'card-sub' }, '已完成子任务：' + detail.planCompleted.join('、'))
      : null,
    (detail.steps || []).length
      ? h('ol', { class: 'timeline' }, detail.steps.map(checkpointStepItem))
      : h('p', { class: 'empty' }, '快照无步骤记录'),
  );
}

async function renderCheckpoints(root) {
  const params = new URLSearchParams(window.location.search);
  let session = params.get('session') || '';

  const input = h('input', { placeholder: 'session / run ID', value: session });
  const listBox = h('div', {});
  const detailBox = h('div', { class: 'card-sub' }, '选择列表中的「查看」加载只读快照');

  const loadDetail = async (agentId) => {
    detailBox.replaceChildren(h('p', { class: 'empty' }, '加载中...'));
    try {
      const detail = await api('/api/v1/checkpoints/' + encodeURIComponent(agentId));
      detailBox.replaceChildren(renderCheckpointDetail(detail));
    } catch (error) {
      detailBox.replaceChildren(h('p', { class: 'empty' }, '快照读取失败：' + error.message));
    }
  };

  const load = async () => {
    listBox.replaceChildren(h('p', { class: 'empty' }, '加载中...'));
    const search = new URLSearchParams();
    if (session) search.set('session', session);
    const suffix = search.toString();
    const data = await api('/api/v1/checkpoints' + (suffix ? '?' + suffix : ''));
    const source = sourceLine(data.source, data.note);
    const items = data.items || [];
    if (data.source === 'unavailable') {
      listBox.replaceChildren(source);
      return;
    }
    if (!items.length) {
      listBox.replaceChildren(
        source,
        h('p', { class: 'empty' }, session ? '该 session 暂无 checkpoint' : '输入 session 后查询'),
      );
      return;
    }
    listBox.replaceChildren(
      source,
      table(
        ['Agent', 'Session', '状态', '轮次', '工具', '保存时间', '操作'],
        items.map((item) => [
          h('span', { class: 'node-id' }, item.agentId || '-'),
          item.sessionId || '-',
          statusBadge(item.status),
          String(item.turnCount || 0),
          String(item.totalTools || 0),
          formatTime(item.savedAt),
          h('button', { type: 'button', class: 'small', onclick: () => loadDetail(item.agentId) }, '查看'),
        ]),
      ),
    );
  };

  const submit = async () => {
    session = input.value.trim();
    const next = new URLSearchParams();
    if (session) next.set('session', session);
    const suffix = next.toString();
    window.history.replaceState(null, '', suffix ? '?' + suffix : window.location.pathname);
    await load();
  };

  const form = h(
    'form',
    { class: 'form-row' },
    field('Session / Run', input),
    h('div', { class: 'form-actions' }, h('button', { type: 'submit', class: 'primary' }, '查询')),
  );
  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    try {
      await submit();
    } catch (error) {
      showError('查询失败：' + error.message, () => submit());
    }
  });

  root.replaceChildren(
    h(
      'section',
      { class: 'card' },
      h('h3', {}, 'Checkpoint 列表（只读）'),
      h('p', { class: 'card-sub' }, '仅列出与查看既有 checkpoint，不提供恢复 / 写入 / 重跑操作。'),
      form,
      listBox,
    ),
    h('section', { class: 'card' }, h('h3', {}, '只读快照'), detailBox),
  );

  await load();
}

/* ---------- DevUI: Interactive Playground ---------- */

function drawPlaygroundLatency(svg, turns) {
  const width = 640;
  const height = 44 + Math.max(1, turns.length) * 26;
  const pad = { left: 96, right: 72, top: 14 };
  svg.setAttribute('viewBox', '0 0 ' + width + ' ' + height);
  svg.replaceChildren();
  const max = turns.reduce((m, t) => Math.max(m, Number(t.durationMs) || 0), 0);
  if (!turns.length || max <= 0) {
    svg.append(svgText(width / 2, 32, '运行后显示各轮次耗时分布', { 'text-anchor': 'middle' }));
    return;
  }
  const innerW = width - pad.left - pad.right;
  turns.forEach((t, idx) => {
    const y = pad.top + idx * 26;
    const w = Math.max(3, ((Number(t.durationMs) || 0) / max) * innerW);
    svg.append(svgText(pad.left - 8, y + 12, 'Turn ' + (t.turn || idx + 1), { 'text-anchor': 'end', 'font-size': 12 }));
    svg.append(svgEl('rect', { x: pad.left, y: y + 2, width: w.toFixed(1), height: 14, rx: 3, fill: '#4f8cff' }));
    svg.append(svgText(pad.left + w + 6, y + 13, (t.durationMs || 0) + ' ms · ' + (t.tokens || 0) + ' tok', { 'font-size': 11 }));
  });
}

async function renderPlayground(root) {
  const promptInput = h('textarea', { placeholder: '输入要测试的 Agent 指令，例如：检查当前集群节点与 WASM 沙箱状态...' });
  const sysInput = h('input', { placeholder: 'System Prompt（可选）' });
  const modelSelect = h(
    'select',
    {},
    h('option', { value: 'synth-default' }, 'synth-default'),
    h('option', { value: 'synth-fast' }, 'synth-fast'),
    h('option', { value: 'synth-reasoning' }, 'synth-reasoning'),
  );
  const maxTurnsInput = h('input', { type: 'number', min: '1', max: '16', value: '4' });
  const streamCheck = h('input', { type: 'checkbox' });
  const runBtn = h('button', { type: 'submit', class: 'primary' }, '运行 Agent');

  const statsBox = h('div', { class: 'stat-grid' });
  const latencySvg = svgEl('svg', { viewBox: '0 0 640 70', role: 'img', 'aria-label': 'Playground 轮次耗时' });
  drawPlaygroundLatency(latencySvg, []);
  const outputBox = h('div', {}, h('p', { class: 'empty' }, '输入 Prompt 并点击「运行 Agent」开始交互式调试'));

  const renderResult = (res) => {
    const turns = res.turns || [];
    statsBox.replaceChildren(
      stat('Run ID', res.runId || '-'),
      stat('轮次', turns.length),
      stat('总 Token', res.TotalTokens || res.totalTokens || 0, 'Prompt ' + (res.promptTokens || 0) + ' / Comp ' + (res.completionTokens || 0)),
      stat('总耗时', (res.totalDurationMs || 0) + ' ms'),
    );
    drawPlaygroundLatency(latencySvg, turns);

    const turnNodes = turns.map((t) =>
      h(
        'div',
        { class: 'turn-card' },
        h(
          'div',
          { class: 'turn-head' },
          h('div', { class: 'form-actions' }, badge('Turn ' + (t.turn || 0), 'ok'), badge(t.role || 'assistant')),
          h('span', { class: 'cap-meta' }, (t.tokens || 0) + ' tokens · ' + (t.durationMs || 0) + ' ms'),
        ),
        t.content ? h('p', {}, t.content) : null,
        (t.toolCalls || []).map((tc) =>
          h(
            'div',
            { class: 'tool-call-box' },
            h(
              'div',
              { class: 'turn-head' },
              h('span', { class: 'node-id' }, 'Tool: ' + (tc.name || '-')),
              badge((tc.status || 'ok') + ' · ' + (tc.durationMs || 0) + ' ms', tc.status === 'error' ? 'bad' : 'ok'),
            ),
            tc.args ? h('code', { class: 'args' }, 'args: ' + tc.args) : null,
            tc.result ? h('code', { class: 'args', style: 'margin-top:4px' }, 'result: ' + tc.result) : null,
          ),
        ),
      ),
    );
    outputBox.replaceChildren(
      res.output ? h('div', { class: 'alert alert-info' }, res.output) : null,
      ...turnNodes,
    );
  };

  const form = h(
    'form',
    {},
    field('Prompt', promptInput),
    h(
      'div',
      { class: 'form-row', style: 'margin-top:10px' },
      field('System Prompt', sysInput),
      field('模型', modelSelect),
      field('最大轮次', maxTurnsInput),
    ),
    h(
      'div',
      { class: 'form-actions', style: 'margin-top:8px' },
      runBtn,
      h('label', { class: 'form-actions', style: 'font-size:13px;color:var(--text-dim)' }, streamCheck, 'SSE 流式输出'),
    ),
  );

  form.addEventListener('submit', async (ev) => {
    ev.preventDefault();
    const prompt = promptInput.value.trim();
    if (!prompt) {
      showError('请输入 Prompt');
      return;
    }
    hideError();
    runBtn.disabled = true;
    runBtn.textContent = '执行中...';
    try {
      const payload = {
        prompt,
        systemPrompt: sysInput.value.trim(),
        model: modelSelect.value,
        maxTurns: Number(maxTurnsInput.value) || 4,
        stream: Boolean(streamCheck.checked),
      };
      if (!payload.stream) {
        const res = await postJSON('/api/v1/playground/run', payload);
        renderResult(res);
      } else {
        const res = await fetch('/api/v1/playground/run', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' },
          body: JSON.stringify(payload),
        });
        if (res.headers.get('X-Data-Source') === 'demo') demoSeen = true;
        if (!res.ok) throw new Error('HTTP ' + res.status);
        const text = await res.text();
        let finalResp = null;
        for (const block of text.split('\n\n')) {
          const lines = block.split('\n');
          const evLine = lines.find((l) => l.startsWith('event: '));
          const dataLine = lines.find((l) => l.startsWith('data: '));
          if (evLine && dataLine && evLine.slice(7).trim() === 'done') {
            finalResp = JSON.parse(dataLine.slice(6));
          }
        }
        if (finalResp) renderResult(finalResp);
      }
      updateDemoBadge();
    } catch (err) {
      showError('运行失败：' + err.message);
    } finally {
      runBtn.disabled = false;
      runBtn.textContent = '运行 Agent';
    }
  });

  root.replaceChildren(
    h('section', { class: 'card' }, h('h3', {}, '交互式 Agent Playground'), form),
    statsBox,
    h('section', { class: 'card' }, h('h3', {}, '轮次耗时分布（SVG）'), latencySvg),
    h('section', { class: 'card' }, h('h3', {}, '执行轨迹与工具调用'), outputBox),
  );
}

/* ---------- DevUI: StateGraph & HITL ---------- */

function drawGraphTopology(svg, topo) {
  const width = 740;
  const height = 280;
  svg.setAttribute('viewBox', '0 0 ' + width + ' ' + height);
  svg.replaceChildren();

  const nodes = topo.nodes || [];
  const edges = topo.edges || [];
  if (!nodes.length) {
    svg.append(svgText(width / 2, height / 2, '暂无 StateGraph 拓扑数据', { 'text-anchor': 'middle' }));
    return;
  }

  const nodeMap = {};
  nodes.forEach((n) => { nodeMap[n.id] = n; });

  const statusColor = (st) => {
    if (st === 'completed') return '#27ae60';
    if (st === 'interrupted') return '#f39c12';
    if (st === 'active') return '#4f8cff';
    return '#3b4a6b';
  };

  // 先画有向边与箭头
  edges.forEach((edge) => {
    const from = nodeMap[edge.from];
    const to = nodeMap[edge.to];
    if (!from || !to) return;
    const x1 = from.x;
    const y1 = from.y;
    const x2 = to.x;
    const y2 = to.y;
    svg.append(svgEl('line', {
      x1, y1, x2, y2,
      stroke: '#4f648d',
      'stroke-width': 1.8,
    }));

    // 箭头多边形
    const angle = Math.atan2(y2 - y1, x2 - x1);
    const tipX = x2 - Math.cos(angle) * 44;
    const tipY = y2 - Math.sin(angle) * 20;
    const arrowLen = 8;
    const p1x = tipX - arrowLen * Math.cos(angle - Math.PI / 6);
    const p1y = tipY - arrowLen * Math.sin(angle - Math.PI / 6);
    const p2x = tipX - arrowLen * Math.cos(angle + Math.PI / 6);
    const p2y = tipY - arrowLen * Math.sin(angle + Math.PI / 6);
    svg.append(svgEl('polygon', {
      points: tipX.toFixed(1) + ',' + tipY.toFixed(1) + ' ' + p1x.toFixed(1) + ',' + p1y.toFixed(1) + ' ' + p2x.toFixed(1) + ',' + p2y.toFixed(1),
      fill: '#7fa4e8',
    }));

    if (edge.label) {
      svg.append(svgText((x1 + x2) / 2, (y1 + y2) / 2 - 6, edge.label, {
        'text-anchor': 'middle',
        'font-size': 10.5,
        fill: '#8b97b5',
      }));
    }
  });

  // 再画节点
  nodes.forEach((node) => {
    const w = 104;
    const hgt = 42;
    const color = statusColor(node.status);
    svg.append(svgEl('rect', {
      x: node.x - w / 2,
      y: node.y - hgt / 2,
      width: w,
      height: hgt,
      rx: 8,
      fill: '#171e2e',
      stroke: color,
      'stroke-width': 2,
    }));
    svg.append(svgText(node.x, node.y - 2, node.label || node.id, {
      'text-anchor': 'middle',
      'font-size': 12,
      fill: '#dce3f0',
    }));
    svg.append(svgText(node.x, node.y + 13, (node.kind || 'node') + ' · ' + (node.status || 'idle'), {
      'text-anchor': 'middle',
      'font-size': 9.5,
      fill: color,
    }));
  });
}

async function renderGraph(root) {
  const [topo, interrupts] = await Promise.all([
    api('/api/v1/graph/topology'),
    api('/api/v1/graph/interrupts'),
  ]);

  const topoSvg = svgEl('svg', { viewBox: '0 0 740 280', role: 'img', 'aria-label': 'StateGraph 拓扑图' });
  drawGraphTopology(topoSvg, topo);

  const pendingCount = interrupts.filter((i) => i.status === 'pending').length;

  const interruptCards = interrupts.length
    ? interrupts.map((intr) => {
        const commentInput = h('input', { placeholder: '审批备注（可选）', style: 'flex:1' });
        const act = async (decision) => {
          try {
            await postJSON('/api/v1/graph/resume', {
              interruptId: intr.id,
              decision,
              comment: commentInput.value.trim(),
            });
            await currentRefresh();
          } catch (err) {
            showError('审批操作失败：' + err.message, currentRefresh);
          }
        };
        return h(
          'div',
          { class: 'interrupt-card' + (intr.status !== 'pending' ? ' resolved' : '') },
          h(
            'div',
            { class: 'turn-head' },
            h('div', { class: 'form-actions' }, badge(intr.nodeId || '-', 'warn'), h('span', { class: 'node-id' }, intr.action || intr.id)),
            statusBadge(intr.status === 'approved' ? 'completed' : intr.status === 'rejected' ? 'failed' : 'pending'),
          ),
          h('p', { style: 'margin-bottom:6px' }, intr.reason || '-'),
          intr.payload ? h('code', { class: 'args', style: 'margin-bottom:8px' }, intr.payload) : null,
          intr.status === 'pending'
            ? h(
                'div',
                { class: 'form-actions' },
                commentInput,
                h('button', { type: 'button', class: 'primary small', onclick: () => act('approve') }, '批准继续'),
                h('button', { type: 'button', class: 'danger small', onclick: () => act('reject') }, '拒绝'),
              )
            : h('p', { class: 'cap-meta' }, '已处理（' + intr.status + '）' + (intr.comment ? ' · 备注：' + intr.comment : '')),
        );
      })
    : [h('p', { class: 'empty' }, '当前无待审批 HITL 中断')];

  const forks = topo.forks || [];
  const forkRows = forks.map((f) => [
    h('span', { class: 'node-id' }, f.checkpointId),
    f.parentId || '-',
    f.nodeId || '-',
    badge(f.branchLabel || 'main'),
    String(f.turn || 0),
    h('code', { class: 'args' }, f.statePreview || '-'),
    formatTime(f.createdAt),
  ]);

  root.replaceChildren(
    h(
      'div',
      { class: 'stat-grid' },
      stat('状态图', topo.name || topo.graphId || '-'),
      stat('节点数', (topo.nodes || []).length),
      stat('待审批 HITL', pendingCount),
      stat('Checkpoint 分叉', forks.length),
    ),
    h(
      'section',
      { class: 'card' },
      h('h3', {}, 'StateGraph 实时拓扑（离线 SVG）'),
      h('div', { class: 'graph-svg-wrap' }, topoSvg),
    ),
    h('section', { class: 'card' }, h('h3', {}, 'HITL 人工审批队列'), ...interruptCards),
    h(
      'section',
      { class: 'card' },
      h('h3', {}, 'Checkpoint Fork 预览'),
      table(['Checkpoint', '父节点', '图节点', '分支', 'Turn', '状态快照', '时间'], forkRows),
    ),
  );
}

/* ---------- DevUI: WASM Security & Signature ---------- */

function drawWasmSigChart(svg, plugins) {
  const width = 640;
  const height = 80;
  svg.setAttribute('viewBox', '0 0 ' + width + ' ' + height);
  svg.replaceChildren();
  const total = plugins.length;
  if (!total) {
    svg.append(svgText(width / 2, 44, '暂无已注册 WASM 插件', { 'text-anchor': 'middle' }));
    return;
  }
  const verified = plugins.filter((p) => p.signatureValid).length;
  const barW = 520;
  const okW = (verified / total) * barW;
  svg.append(svgText(20, 26, 'Ed25519 验签通过率：' + verified + '/' + total, { 'font-size': 12, fill: '#dce3f0' }));
  svg.append(svgEl('rect', { x: 20, y: 38, width: barW, height: 18, rx: 5, fill: '#2a3550' }));
  svg.append(svgEl('rect', { x: 20, y: 38, width: okW.toFixed(1), height: 18, rx: 5, fill: '#27ae60' }));
  svg.append(svgText(552, 51, Math.round((verified / total) * 100) + '%', { 'font-size': 12, fill: '#7ee2a8' }));
}

async function renderWasmSecurity(root) {
  const report = await api('/api/v1/wasm/plugins');
  const inv0 = report.inv0 || {};
  const plugins = report.plugins || [];
  const sigSvg = svgEl('svg', { viewBox: '0 0 640 80', role: 'img', 'aria-label': 'WASM Ed25519 验签分布' });
  drawWasmSigChart(sigSvg, plugins);

  const rows = plugins.map((p) => [
    h('span', { class: 'node-id' }, p.name || p.id),
    p.version || '-',
    badge(p.stage || '-'),
    badge(p.signatureValid ? 'Ed25519 已验签' : '未验签', p.signatureValid ? 'ok' : 'bad'),
    h('code', { class: 'args' }, p.keyFingerprint || '-'),
    h('code', { class: 'args' }, p.artifactSha256 ? p.artifactSha256.slice(0, 16) + '...' : '-'),
    p.sandboxRuntime || 'wazero',
    h('div', {}, (p.capabilities || []).map((c) => h('span', { class: 'tag' }, c))),
  ]);

  root.replaceChildren(
    h(
      'div',
      { class: 'inv0-banner' },
      h('h3', { style: 'margin-bottom:6px' }, 'INV-0 安全边界：宿主零写入 / 零加载 + wazero 沙箱受控执行'),
      h('p', { class: 'cap-meta' }, '策略基准：' + (inv0.policyRef || 'AGENTS.md §2.3 INV-0') + ' · 确定性断言：' + (inv0.assertionsVerified || 'A1-A8')),
    ),
    h(
      'div',
      { class: 'stat-grid' },
      stat('INV-0 强制执行', inv0.enforced ? '已启用' : '未启用'),
      stat('宿主写入/加载', '0 / 0', inv0.hostCodeWrite || 'zero'),
      stat('沙箱运行时', inv0.sandboxRuntime || 'wazero'),
      stat('已注册插件', plugins.length),
    ),
    h('section', { class: 'card' }, h('h3', {}, '签名验证覆盖率（SVG）'), sigSvg),
    h(
      'section',
      { class: 'card' },
      h('h3', {}, 'WASM 插件安全清单'),
      table(['插件', '版本', '阶段', 'Ed25519 签名', '公钥指纹', 'Artifact SHA-256', '沙箱', '能力声明'], rows),
    ),
  );
}

/* ---------- DevUI: Eval Regression ---------- */

function drawEvalChart(svg, graders) {
  const width = 640;
  const height = 44 + Math.max(1, graders.length) * 28;
  const pad = { left: 140, right: 80, top: 14 };
  svg.setAttribute('viewBox', '0 0 ' + width + ' ' + height);
  svg.replaceChildren();
  if (!graders.length) {
    svg.append(svgText(width / 2, 32, '暂无评分器统计数据', { 'text-anchor': 'middle' }));
    return;
  }
  const innerW = width - pad.left - pad.right;
  graders.forEach((g, idx) => {
    const y = pad.top + idx * 28;
    const rate = clamp(Number(g.pass_rate) || 0, 0, 1);
    const barW = Math.max(3, rate * innerW);
    const color = rate >= 0.9 ? '#27ae60' : rate >= 0.7 ? '#f39c12' : '#e74c3c';
    svg.append(svgText(pad.left - 8, y + 12, g.grader || '-', { 'text-anchor': 'end', 'font-size': 12 }));
    svg.append(svgEl('rect', { x: pad.left, y: y + 2, width: innerW, height: 14, rx: 3, fill: '#222c42' }));
    svg.append(svgEl('rect', { x: pad.left, y: y + 2, width: barW.toFixed(1), height: 14, rx: 3, fill: color }));
    svg.append(svgText(pad.left + innerW + 8, y + 13, Math.round(rate * 100) + '% (' + g.passed + '/' + g.total + ')', { 'font-size': 11 }));
  });
}

async function renderEval(root) {
  const resp = await api('/api/v1/eval/runs');
  const runs = resp.runs || [];
  const latest = runs[0] || null;
  const reg = latest && latest.regression ? latest.regression : null;
  const graders = latest && latest.grader_breakdown ? latest.grader_breakdown : [];
  const cases = latest && latest.cases ? latest.cases : [];

  const evalSvg = svgEl('svg', { viewBox: '0 0 640 120', role: 'img', 'aria-label': 'Eval 评分器通过率' });
  drawEvalChart(evalSvg, graders);

  const runRows = runs.map((r) => {
    const delta = r.regression ? Number(r.regression.pass_rate_delta || 0) : 0;
    const deltaText = (delta >= 0 ? '+' : '') + (delta * 100).toFixed(1) + '%';
    return [
      h('span', { class: 'node-id' }, r.runId || '-'),
      r.set_name || '-',
      pct(r.pass_rate),
      Number(r.avg_score || 0).toFixed(2),
      r.passed + ' / ' + r.total,
      badge(deltaText, r.regression && r.regression.regressed ? 'bad' : 'ok'),
      (r.durationMs || 0) + ' ms',
      formatTime(r.createdAt),
    ];
  });

  const caseRows = cases.map((c) => [
    h('span', { class: 'node-id' }, c.id),
    c.name || '-',
    badge(c.passed ? '通过' : '失败', c.passed ? 'ok' : 'bad'),
    Number(c.score || 0).toFixed(2),
    (c.grades || []).map((g) => g.grader + (g.reason ? ': ' + g.reason : '')).join('；') || '-',
  ]);

  root.replaceChildren(
    reg && reg.regressed
      ? h('div', { class: 'alert alert-error', role: 'alert' }, '检测到基线回归：' + (reg.summary || '') + '（回归用例：' + (reg.regressed_cases || []).join('、') + '）')
      : null,
    h(
      'div',
      { class: 'stat-grid' },
      stat('最新通过率', latest ? pct(latest.pass_rate) : '-', latest ? latest.set_name : ''),
      stat('平均分', latest ? Number(latest.avg_score || 0).toFixed(2) : '-'),
      stat('基线对比', reg ? ((reg.pass_rate_delta >= 0 ? '+' : '') + (reg.pass_rate_delta * 100).toFixed(1) + '%') : '-'),
      stat('回归用例数', reg && reg.regressed_cases ? reg.regressed_cases.length : 0),
    ),
    h('section', { class: 'card' }, h('h3', {}, '评分器拆解（pkg/eval Grader Breakdown）'), evalSvg),
    h(
      'section',
      { class: 'card' },
      h('h3', {}, '评测运行历史'),
      table(['Run ID', 'EvalSet', '通过率', '平均分', '通过/总数', '基线差值', '耗时', '时间'], runRows),
    ),
    h(
      'section',
      { class: 'card' },
      h('h3', {}, '最新运行用例明细'),
      table(['用例 ID', '名称', '状态', '得分', '评分详情'], caseRows),
    ),
  );
}

/* ---------- 帮助 ---------- */

function renderHelp(root) {
  root.replaceChildren(
    h(
      'section',
      { class: 'card' },
      h('h3', {}, '面板说明'),
      h(
        'dl',
        {},
        h('dt', {}, '概览'),
        h('dd', {}, '聚合节点在线数、蒸馏统计、能力脉搏与近期实验。'),
        h('dt', {}, '混沌实验'),
        h('dd', {}, '创建 / 查看 / 中止故障注入实验。破坏性故障提交前需二次确认。'),
        h('dt', {}, '集群'),
        h('dd', {}, '节点拓扑、领导者、哈希环与分片分布。'),
        h('dt', {}, '学习'),
        h('dd', {}, '知识蒸馏统计、能力雷达、成长曲线与管道指标。'),
        h('dt', {}, '市场'),
        h('dd', {}, 'Agent 模板搜索、部署，以及已部署实例的启停。'),
        h('dt', {}, '自治 / 技能 / A2A / 实时'),
        h('dd', {}, '自治目标恢复、技能校验与弃用、A2A 互操作状态、实时会话打断。'),
      ),
    ),
    h(
      'section',
      { class: 'card' },
      h('h3', {}, '离线与数据源'),
      h('p', {}, '本面板由 Go 二进制内嵌，单命令启动，不依赖 Node、npm 或任何外网 CDN。'),
      h('p', { class: 'card-sub' }, '所有数据来自本地 /api/v1/* 端点；未注入真实服务时端点会返回 X-Data-Source: demo，页面右上角显示 demo 数据标识。'),
    ),
    h(
      'section',
      { class: 'card' },
      h('h3', {}, '快捷键'),
      h('dl', {}, h('dt', {}, 'Ctrl / Cmd + R'), h('dd', {}, '立即刷新当前面板（与浏览器刷新相同，页面会自动轮询）。')),
    ),
  );
}

/* ---------- 路由与启动 ---------- */

const PANELS = {
  '/playground': { title: 'Playground', subtitle: 'Interactive Agent Playground', render: renderPlayground },
  '/graph': { title: 'StateGraph & HITL', subtitle: 'Topology & Human-in-the-Loop', render: renderGraph, interval: 5000 },
  '/wasm-security': { title: 'WASM 安全与签名', subtitle: 'Ed25519 & INV-0 Boundary', render: renderWasmSecurity, interval: 10000 },
  '/eval': { title: 'Eval 回归评测', subtitle: 'pkg/eval Regression & Baseline', render: renderEval, interval: 10000 },
  '/': { title: '系统概览', subtitle: 'Overview', render: renderOverview, interval: 10000 },
  '/chaos': { title: '混沌实验', subtitle: 'Chaos Lab · contrib 扩展（默认 Demo）', render: renderChaos, interval: 5000 },
  '/cluster': { title: '集群', subtitle: 'Cluster Dashboard · contrib 扩展（默认 Demo）', render: renderCluster, interval: 5000 },
  '/learning': { title: '学习监控', subtitle: 'Learning Monitor · contrib 扩展（默认 Demo）', render: renderLearning, interval: 10000 },
  '/marketplace': { title: 'Agent 市场', subtitle: 'Agent Marketplace · contrib 扩展（默认 Demo）', render: renderMarketplace },
  '/autonomy': { title: '自治目标', subtitle: 'Autonomy Monitor · contrib 扩展（默认 Demo）', render: renderAutonomy, interval: 5000 },
  '/skills': { title: '技能库', subtitle: 'Skill Library', render: renderSkills },
  '/a2a-interop': { title: 'A2A 协议互操作', subtitle: 'A2A Interop', render: renderA2A },
  '/realtime': { title: '实时控制台', subtitle: 'Realtime Console · contrib 扩展（默认 Demo）', render: renderRealtime, interval: 2000 },
  '/runtime': { title: '运行时', subtitle: 'ReAct Runtime Panels', render: renderRuntime, interval: 5000 },
  '/wasm-signing': { title: 'WASM 验签', subtitle: 'WASM Signing Status', render: renderWasmSigning, interval: 10000 },
  '/checkpoints': { title: 'Checkpoint 回放', subtitle: 'Checkpoint Replay', render: renderCheckpoints },
  '/help': { title: '帮助', subtitle: 'Help', render: renderHelp },
};

function normalizedPath() {
  const path = window.location.pathname.replace(/\/+$/, '');
  return path === '' ? '/' : path;
}

function setActiveNav() {
  const path = normalizedPath();
  document.querySelectorAll('.nav-item').forEach((link) => {
    link.classList.toggle('active', link.dataset.path === path);
  });
}

async function boot() {
  const definition = PANELS[normalizedPath()];
  if (!definition) {
    panelRoot.replaceChildren(h('p', { class: 'empty' }, '未知页面'));
    return;
  }
  document.title = definition.title + ' · Synth Studio';
  document.getElementById('page-title').textContent = definition.title;
  document.getElementById('page-subtitle').textContent = definition.subtitle;
  setActiveNav();

  const refresh = async () => {
    demoSeen = false;
    hideError();
    try {
      await definition.render(panelRoot);
      markUpdated();
    } catch (error) {
      showError('刷新失败：' + (error && error.message ? error.message : String(error)), refresh);
    } finally {
      updateDemoBadge();
    }
  };
  currentRefresh = refresh;

  document.getElementById('refresh-btn').addEventListener('click', refresh);
  await refresh();
  if (definition.interval) window.setInterval(refresh, definition.interval);
}

if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', boot);
} else {
  boot();
}
