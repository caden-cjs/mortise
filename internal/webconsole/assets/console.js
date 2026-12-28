"use strict";
const byId = id => document.getElementById(id);
let filter = "all";
const safeText = value => String(value ?? "");
const shortID = id => id.length > 24 ? `${id.slice(0, 12)}…${id.slice(-8)}` : id;
const timeLabel = value => value ? new Date(value).toLocaleTimeString("zh-CN", {hour:"2-digit", minute:"2-digit", second:"2-digit"}) : "—";

document.querySelectorAll("[data-filter]").forEach(button => button.addEventListener("click", () => {
  filter = button.dataset.filter;
  document.querySelectorAll("[data-filter]").forEach(item => item.classList.toggle("selected", item === button));
  if (window.lastSnapshot) render(window.lastSnapshot);
}));

function render(snapshot) {
  window.lastSnapshot = snapshot;
  const peers = Array.isArray(snapshot.peers) ? snapshot.peers : [];
  const online = peers.filter(peer => peer.online);
  byId("local-peer").textContent = safeText(snapshot.node?.peerId || "未知");
  byId("topology-local-id").textContent = shortID(safeText(snapshot.node?.peerId || "未知"));
  byId("online-count").textContent = String(online.length);
  byId("peer-count").textContent = String(peers.length);
  byId("node-status").textContent = snapshot.stale ? "数据过期" : "运行中";
  byId("node-status").classList.toggle("offline", !!snapshot.stale);
  byId("pulse").className = `pulse ${snapshot.stale ? "stale" : "ok"}`;
  byId("sync-label").textContent = snapshot.stale ? "上次快照 · 数据过期" : "实时快照";
  byId("sync-time").textContent = timeLabel(snapshot.generatedAt);
  byId("topology-summary").textContent = `${online.length} 条已握手直连`;
  const peersContainer = byId("topology-peers"); peersContainer.replaceChildren();
  const links = byId("topology-links"); links.replaceChildren();
  if (!online.length) {
    const empty = document.createElement("div"); empty.className = "empty"; empty.textContent = "尚未发现直连节点"; peersContainer.append(empty);
  } else {
    online.forEach((peer, index) => {
      const card = document.createElement("div"); card.className = "peer-node";
      const dot = document.createElement("span"); dot.className = "dot online";
      const title = document.createElement("strong"); title.textContent = "已握手直连";
      const id = document.createElement("code"); id.title = peer.peerId; id.textContent = shortID(safeText(peer.peerId));
      card.append(dot, title, id); peersContainer.append(card);
      const line = document.createElement("i"); line.style.top = `${22 + index * 31}px`; links.append(line);
    });
  }
  const rows = byId("peer-rows"); rows.replaceChildren();
  const visible = peers.filter(peer => filter === "all" || (filter === "online" ? peer.online : !peer.online));
  if (!visible.length) {
    const row = document.createElement("tr"), cell = document.createElement("td"); cell.colSpan = 4; cell.className = "empty"; cell.textContent = peers.length ? "此筛选下暂无节点" : "尚未发现节点"; row.append(cell); rows.append(row);
  }
  visible.forEach(peer => {
    const row = document.createElement("tr");
    const id = document.createElement("td"); id.className = "peer-id"; id.textContent = safeText(peer.peerId);
    const state = document.createElement("td"), badge = document.createElement("span"); badge.className = `peer-state ${peer.online ? "online" : "offline"}`; badge.textContent = peer.online ? "● 在线" : "○ 离线"; state.append(badge);
    const count = document.createElement("td"); count.textContent = peer.online ? String(peer.connections) : "—";
    const seen = document.createElement("td"); seen.textContent = timeLabel(peer.lastSeen);
    row.append(id, state, count, seen); rows.append(row);
  });
  const events = Array.isArray(snapshot.events) ? snapshot.events : [];
  const list = byId("event-list"); list.replaceChildren();
  byId("event-range").textContent = snapshot.eventsTruncated ? "仅显示最近 128 条 · 更早记录已截断" : `${events.length} 条记录`;
  if (!events.length) { const empty = document.createElement("li"); empty.className = "empty"; empty.textContent = "暂无事件"; list.append(empty); }
  [...events].reverse().forEach(event => {
    const item = document.createElement("li"), at = document.createElement("time"), tag = document.createElement("span"), peer = document.createElement("code");
    at.textContent = timeLabel(event.at); tag.className = `event-tag ${event.status === "left" ? "left" : ""}`; tag.textContent = event.status === "left" ? "已断开" : "已加入"; peer.textContent = safeText(event.peerId); item.append(at, tag, peer); list.append(item);
  });
}

async function refresh() {
  try {
    const response = await fetch("/api/v1/snapshot", {cache:"no-store", credentials:"same-origin", headers:{"Accept":"application/json"}});
    if (!response.ok) throw new Error("snapshot unavailable");
    render(await response.json());
  } catch (_) {
    byId("node-status").textContent = "快照不可用";
    byId("node-status").classList.add("offline");
    byId("pulse").className = "pulse stale";
    byId("sync-label").textContent = "读取失败 · 保留上次快照";
  }
}
refresh();
window.setInterval(refresh, 2000);
