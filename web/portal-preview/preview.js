'use strict';
// Fixed synthetic display fixture. No network, discovery, links or real credentials.
const samples = Object.freeze([
  { label: '开发工作站 A', platform: 'macOS', state: 'online', agents: ['Codex', 'OpenCode'], seen: '20 秒前' },
  { label: '开发工作站 B', platform: 'Windows', state: 'online', agents: ['Codex', 'Claude Code'], seen: '8 秒前' },
  { label: '测试主机 C', platform: 'Linux', state: 'offline', agents: ['OpenCode'], seen: '2 分钟前' },
  { label: '测试主机 D', platform: 'Windows', state: 'unknown', agents: [], seen: '未收到状态' },
  { label: '测试主机 E', platform: 'Linux', state: 'expired', agents: ['Claude Code'], seen: '记录已过期' }
]);
const statusLabels = { online: '在线', offline: '离线', unknown: '未知', expired: '已过期' };
const el = id => document.getElementById(id);
function node(tag, className, value) {
  const n = document.createElement(tag);
  if (className) n.className = className;
  if (value !== undefined) n.textContent = String(value);
  return n;
}
function card(sample) {
  const article = node('article', 'card');
  article.dataset.state = sample.state;
  const head = node('div', 'card-head');
  const title = node('div');
  title.append(node('h3', '', sample.label), node('span', 'platform', sample.platform));
  const status = node('span', 'status', statusLabels[sample.state]);
  status.dataset.state = sample.state;
  head.append(title, status);
  const agentGroup = node('div');
  const tags = node('div', 'agent-tags');
  for (const agent of sample.agents) tags.append(node('span', 'tag', agent));
  if (!sample.agents.length) tags.append(node('span', 'seen', '暂无目录'));
  agentGroup.append(node('div', 'meta-label', '支持的 Agent'), tags);
  const note = node('div');
  note.append(node('div', 'meta-label', '最后状态'), node('div', 'seen', sample.seen));
  const button = node('button', '', '旁观入口 · 尚未接入');
  button.type = 'button';
  button.disabled = true;
  article.append(head, agentGroup, note, button);
  return article;
}
const counts = {};
for (const state of Object.keys(statusLabels)) counts[state] = samples.filter(s => s.state === state).length;
for (const [state, label] of Object.entries(statusLabels)) {
  const stat = node('div', 'stat');
  stat.append(node('span', '', label), node('strong', '', counts[state]));
  el('stats').append(stat);
}
function render() {
  const query = el('search').value.trim().toLocaleLowerCase();
  const chosen = el('status-filter').value;
  const visible = samples.filter(s =>
    (chosen === 'all' || s.state === chosen) &&
    [s.label, s.platform, ...s.agents].join(' ').toLocaleLowerCase().includes(query));
  el('host-cards').replaceChildren(...visible.map(card));
  el('record-count').textContent = '显示 ' + visible.length + ' / ' + samples.length + ' 台模拟主机';
  el('empty').hidden = visible.length !== 0;
}
el('search').addEventListener('input', render);
el('status-filter').addEventListener('change', render);
for (const button of document.querySelectorAll('[data-theme-value]')) {
  button.addEventListener('click', () => {
    document.documentElement.dataset.theme = button.dataset.themeValue;
    for (const item of document.querySelectorAll('[data-theme-value]')) {
      item.setAttribute('aria-pressed', String(item === button));
    }
  });
}
render();

