"""Each computer's load and where the hub would put new work (GET /api/v1/assistant/machine-resources, #29570), from the
samples /metrics draws (moved from mock_hub.py; it reads mock_hub.py's fixtures through d.hub).

MOCK_RESOURCES=none: a hub from before the route, which answers 404.
"""
import os


def register(d):
    hub = d.hub

    def answer(h, req):
        if os.environ.get("MOCK_RESOURCES") == "none":
            return h.send_json({"error": "not found"}, 404)
        return h.send_json(machine_resources(hub))

    d.route("GET", "/api/v1/assistant/machine-resources", answer)


def machine_resources(hub):
    """GET /api/v1/assistant/machine-resources (#29570): each computer's load now, from the samples /metrics draws, and
    the placement recommendations the hub ranks: the eligible computers first (more free memory, then a lower load per
    core), then the ones it would not put work on, each with why. Summaries and reasons in the hub's words (Chinese,
    as the mock's other answers). MOCK_RESOURCES=none: a hub before the route (404)."""
    def gb(n):
        return f"{n / hub.GB:.1f} GB"
    machines, ranked, out = [], [], []
    for m in hub.MACHINES:
        mid = m["id"]
        if not hub.kept(mid):
            continue
        lat, sys_ = hub.metric_latest(mid), hub.SYSTEMS.get(mid, {})
        cores = sys_.get("cores")
        online = bool(m["online"] and lat)
        working = sum(1 for x in hub.SESSIONS if x.get("machine_id") == mid and x.get("status") == "working")
        mem_total = lat["mem_total"] if lat else sys_.get("memory")
        mem_free = (lat["mem_total"] - lat["mem_used"]) if lat else None
        summary = {"id": mid, "name": m["name"], "state": "online" if online else "offline", "online": online,
                   "os": sys_.get("os"), "arch": sys_.get("arch"), "cores": cores,
                   "cpu_busy_percent": lat["cpu"] if lat else None, "load_1m": lat["load"] if lat else None,
                   "memory_available_bytes": mem_free, "memory_total_bytes": mem_total,
                   "disk_free_bytes": (lat["disk_total"] - lat["disk_used"]) if lat else None, "disk_total_bytes": lat["disk_total"] if lat else None,
                   "rx_bytes_per_sec": lat["net_rx"] if lat else None, "tx_bytes_per_sec": lat["net_tx"] if lat else None,
                   "sample_age_seconds": 4 if lat else None, "working_agents": working if online else None,
                   "failing_launchers": [], "is_hub": mid == "server"}
        machines.append(summary)
        per_core = (lat["load"] / cores) if lat and cores else None
        headroom = {"memory_available_bytes": mem_free, "memory_total_bytes": mem_total, "working_agents": working,
                    "cores": cores, "load_1m": lat["load"] if lat else None,
                    "load_per_core": round(per_core, 2) if per_core is not None else None}
        why = []
        if not online:
            why.append({"key": "offline", "reason": "电脑离线，连不上"})
        else:
            if lat["cpu"] >= 90 or (per_core or 0) >= 1.5:
                why.append({"key": "load_per_core", "reason": f"负载太高：每核 {per_core:.1f}（上限 1.5），CPU {lat['cpu']:.0f}%",
                            "args": {"load": f"{per_core:.1f}", "limit": "1.5"}})
            if mem_free is not None and mem_free < 8 * hub.GB:
                why.append({"key": "min_memory", "reason": f"可用内存 {gb(mem_free)}，低于 8.0 GB",
                            "args": {"available": gb(mem_free), "limit": "8.0 GB"}})
        rec = {"machine_id": mid, "name": m["name"], "eligible": not why, "is_hub": mid == "server",
               "headroom": headroom if online else None}
        if why:
            rec["summary"] = "暂不建议：" + "；".join(w["reason"] for w in why)
            rec["exclusions"] = why
        else:
            rec["summary"] = f"可用内存 {gb(mem_free)}，每核负载 {per_core:.1f}，{working} 个 Agent 在跑"
        ranked.append((not rec["eligible"], -(mem_free or 0), per_core or 0, rec))
    for i, (_, _, _, rec) in enumerate(sorted(ranked, key=lambda x: x[:3])):
        if rec["eligible"]:
            rec["rank"] = i + 1
        out.append(rec)
    return {"machines": machines, "recommendations": out, "complete": True, "excluded_count": 0}
