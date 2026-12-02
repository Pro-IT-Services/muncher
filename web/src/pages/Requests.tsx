import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type MediaRequest, type Target } from "../api";
import { Alert, Field } from "../components";
import { useLiveEvent } from "../events";
import { relative, when } from "../format";
import { Poster } from "../media";
import { Link, navigate } from "../router";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

const STATUS: Record<string, [string, string]> = {
  pending: ["Waiting for approval", "warn-badge"],
  approved: ["Approved", "muted-badge"],
  declined: ["Declined", "danger-badge"],
  processing: ["On its way", "muted-badge"],
  partial: ["Partly here", "ok-badge"],
  available: ["Here", "ok-badge"],
  failed: ["Could not be sent", "danger-badge"],
};

export function StatusBadge({ status, className = "" }: { status: string; className?: string }) {
  const [label, cls] = STATUS[status] ?? [status, "muted-badge"];
  return <span className={`badge ${cls} ${className}`.trim()}>{label}</span>;
}

const FILTERS: [string, string][] = [
  ["open", "Open"],
  ["pending", "Waiting for approval"],
  ["available", "Here"],
  ["declined", "Declined"],
  ["failed", "Could not be sent"],
  ["", "All"],
];

export function RequestsPage({ isAdmin, status, mine }: { isAdmin: boolean; status: string; mine: boolean }) {
  const [list, setList] = useState<MediaRequest[]>([]);
  const [total, setTotal] = useState(0);
  const [error, setError] = useState("");
  const [loaded, setLoaded] = useState(false);

  const load = useCallback(() => {
    const q = new URLSearchParams({ status, limit: "100" });
    if (mine) q.set("mine", "1");
    api
      .get<{ total: number; results: MediaRequest[] }>(`/api/v1/requests?${q}`)
      .then((r) => {
        setList(r.results);
        setTotal(r.total);
        setLoaded(true);
      })
      .catch((e) => setError(message(e)));
  }, [status, mine]);
  useEffect(load, [load]);
  useLiveEvent("request", load);

  const link = (s: string, m: boolean) => `/requests?status=${encodeURIComponent(s)}${m ? "&mine=1" : ""}`;
  return (
    <>
      <div className="page-head">
        <h1>Requests</h1>
        <span className="actions">
          {!isAdmin && <Link to="/issues">Problems you reported</Link>}
          <button onClick={() => navigate("/discover")}>Find something to request</button>
        </span>
      </div>
      <nav className="tabs" aria-label="Filter">
        {FILTERS.map(([s, label]) => (
          <Link key={s || "all"} to={link(s, mine)} className={status === s ? "tab active" : "tab"}>
            {label}
          </Link>
        ))}
        {isAdmin && (
          <label className="check tab-check">
            <input type="checkbox" checked={mine} onChange={(e) => navigate(link(status, e.target.checked))} /> Only mine
          </label>
        )}
      </nav>
      <Alert>{error}</Alert>
      {loaded && list.length === 0 && <p className="muted">No requests here.</p>}
      <ul className="list requests">
        {list.map((r) => (
          <RequestRow key={r.id} r={r} isAdmin={isAdmin} onChanged={load} />
        ))}
      </ul>
      {total > list.length && <p className="muted small">Showing the newest {list.length} of {total}.</p>}
    </>
  );
}

/** One request with what can be done about it. */
export function RequestRow({ r, isAdmin, onChanged, compact = false }: { r: MediaRequest; isAdmin: boolean; onChanged: () => void; compact?: boolean }) {
  const [error, setError] = useState("");
  const [approving, setApproving] = useState<"approve" | "retry" | null>(null);
  const [busy, setBusy] = useState(false);

  async function act(path: string, body?: unknown, confirmText?: string) {
    if (confirmText && !confirm(confirmText)) return;
    setBusy(true);
    setError("");
    try {
      await api.post(`/api/v1/admin/requests/${r.id}/${path}`, body ?? {});
      onChanged();
    } catch (e) {
      setError(message(e));
    } finally {
      setBusy(false);
    }
  }

  async function decline() {
    const reason = prompt(`Decline the request for ${r.title}? You can tell ${r.requestedBy?.name ?? "them"} why (optional).`, "");
    if (reason === null) return;
    await act("decline", { reason });
  }

  async function remove(own: boolean) {
    if (!confirm(own ? `Withdraw your request for ${r.title}?` : `Remove the request for ${r.title}? This cannot be undone.`)) return;
    try {
      await api.del(`/api/v1/requests/${r.id}`);
      onChanged();
    } catch (e) {
      setError(message(e));
    }
  }

  const seasons = (r.seasons ?? []).map((s) => (s.status === "available" ? `${s.number} ✓` : String(s.number)));
  const own = !isAdmin || r.requestedBy === undefined;
  return (
    <li className="request-row">
      {!compact && (
        <Link to={`/discover/${r.mediaType}/${r.tmdbId}`} className="request-poster" aria-hidden tabIndex={-1}>
          <Poster title={r.title} src={r.posterUrl} />
        </Link>
      )}
      <div className="grow">
        <div>
          <Link to={`/discover/${r.mediaType}/${r.tmdbId}`}>
            <strong>{r.title}</strong>
          </Link>{" "}
          {r.year && <span className="muted">({r.year})</span>} {r.is4k && <span className="badge">4K</span>} <StatusBadge status={r.status} />
        </div>
        <div className="muted small">
          {[
            r.mediaType === "show" ? (seasons.length === 1 ? `Season ${seasons[0]}` : `Seasons ${seasons.join(", ")}`) : "Movie",
            r.requestedBy && isAdmin ? `asked by ${r.requestedBy.name}` : "",
          ]
            .filter(Boolean)
            .join(" · ")}{" "}
          · <span title={when(r.createdAt)}>{relative(r.createdAt)}</span>
        </div>
        {r.note && <div className="small">“{r.note}”</div>}
        {r.status === "declined" && r.declineReason && <div className="small error">{r.declineReason}</div>}
        {r.progress && r.status !== "available" && (
          <div className={r.progress.state === "failed" ? "small error" : "small muted"}>
            {[r.progress.target, r.progress.detail, r.progress.error].filter(Boolean).join(": ")}
          </div>
        )}
        <Alert>{error}</Alert>
      </div>
      <div className="row-actions">
        {r.itemId && (
          <button className="small primary" onClick={() => navigate(`/item/${r.itemId}`)}>
            Watch
          </button>
        )}
        {isAdmin && (r.status === "pending" || r.status === "declined") && (
          <button className="small primary" disabled={busy} onClick={() => setApproving("approve")}>
            Approve
          </button>
        )}
        {isAdmin && r.status === "pending" && (
          <button className="small" disabled={busy} onClick={() => void decline()}>
            Decline
          </button>
        )}
        {isAdmin && (r.status === "failed" || r.status === "approved" || r.status === "processing") && (
          <button className="small" disabled={busy} onClick={() => setApproving("retry")}>
            Send again
          </button>
        )}
        {isAdmin && ["approved", "processing", "partial", "failed"].includes(r.status) && (
          <button className="small" disabled={busy} onClick={() => void act("available", {}, `Mark ${r.title} as here? Do this when you added it by hand.`)}>
            Mark as here
          </button>
        )}
        {own && r.status === "pending" && !isAdmin && (
          <button className="small" onClick={() => void remove(true)}>
            Withdraw
          </button>
        )}
        {isAdmin && (
          <button className="small danger" onClick={() => void remove(false)}>
            Remove
          </button>
        )}
      </div>
      {approving && (
        <ApproveDialog
          r={r}
          retry={approving === "retry"}
          onClose={() => setApproving(null)}
          onDone={() => {
            setApproving(null);
            onChanged();
          }}
        />
      )}
    </li>
  );
}

function ApproveDialog({ r, retry, onClose, onDone }: { r: MediaRequest; retry: boolean; onClose: () => void; onDone: () => void }) {
  const [targets, setTargets] = useState<Target[] | null>(null);
  const [target, setTarget] = useState("");
  const [is4k, setIs4k] = useState(r.is4k);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const kind = r.mediaType === "movie" ? "radarr" : "sonarr";

  useEffect(() => {
    api
      .get<Target[]>("/api/v1/admin/request-targets")
      .then((ts) => setTargets(ts.filter((t) => t.enabled && (t.kind === kind || t.kind === "webhook"))))
      .catch((e) => setError(message(e)));
  }, [kind]);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      await api.post(`/api/v1/admin/requests/${r.id}/${retry ? "retry" : "approve"}`, { targetId: target, is4k });
      onDone();
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  const fallback = targets?.find((t) => t.isDefault && t.kind === kind && t.is4k === is4k) ?? targets?.find((t) => t.isDefault && t.kind === "webhook");
  return (
    <div className="modal-backdrop" onClick={onClose}>
      <form className="card modal" onClick={(e) => e.stopPropagation()} onSubmit={submit} aria-label={`Approve ${r.title}`}>
        <h2>
          {retry ? "Send again" : "Approve"}: {r.title}
        </h2>
        {targets && (
          <Field label="Send to" hint={targets.length === 0 ? "Nothing is set up: add the title by hand; the request closes when it turns up." : undefined}>
            <select value={target} onChange={(e) => setTarget(e.target.value)}>
              <option value="">{fallback ? `Default (${fallback.name})` : "Nowhere: I add it by hand"}</option>
              {targets.map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                  {t.is4k ? " (4K)" : ""}
                </option>
              ))}
            </select>
          </Field>
        )}
        <label className="check">
          <input type="checkbox" checked={is4k} onChange={(e) => setIs4k(e.target.checked)} /> In 4K
        </label>
        <Alert>{error}</Alert>
        <div className="actions">
          <button className="primary" disabled={busy || !targets}>
            {retry ? "Send" : "Approve"}
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </div>
  );
}
