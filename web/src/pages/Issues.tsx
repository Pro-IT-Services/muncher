import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type Issue, type ItemDetail } from "../api";
import { Alert, Field } from "../components";
import { useLiveEvent } from "../events";
import { relative, when } from "../format";
import { Link, navigate } from "../router";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

export const ISSUE_KINDS: Record<Issue["kind"], string> = {
  video: "Picture",
  audio: "Sound",
  subtitle: "Subtitles",
  metadata: "Wrong details or artwork",
  other: "Something else",
};

const itemName = (i: Issue) => (i.showTitle ? `${i.showTitle}: ${i.itemTitle}` : i.itemTitle);

export function IssuesPage({ isAdmin, status }: { isAdmin: boolean; status: string }) {
  const [list, setList] = useState<Issue[] | null>(null);
  const [error, setError] = useState("");
  const load = useCallback(() => {
    api
      .get<Issue[]>(`/api/v1/issues?status=${encodeURIComponent(status)}&limit=200`)
      .then(setList)
      .catch((e) => setError(message(e)));
  }, [status]);
  useEffect(load, [load]);
  useLiveEvent("issue", load);

  return (
    <>
      <h1>{isAdmin ? "Reported problems" : "Problems you reported"}</h1>
      <nav className="tabs" aria-label="Filter">
        {[
          ["open", "Open"],
          ["resolved", "Solved"],
          ["", "All"],
        ].map(([s, label]) => (
          <Link key={s || "all"} to={`/issues?status=${s}`} className={status === s ? "tab active" : "tab"}>
            {label}
          </Link>
        ))}
      </nav>
      <Alert>{error}</Alert>
      {list && list.length === 0 && (
        <p className="muted">Nothing here. Problems with a title are reported from its page ("Report a problem").</p>
      )}
      <ul className="list">
        {(list ?? []).map((i) => (
          <li key={i.id}>
            <div className="grow">
              <Link to={`/issues/${i.id}`}>
                <strong>{itemName(i)}</strong>
              </Link>{" "}
              <span className="badge muted-badge">{ISSUE_KINDS[i.kind]}</span>{" "}
              {i.status === "resolved" ? <span className="badge ok-badge">Solved</span> : <span className="badge warn-badge">Open</span>}
              <div className="muted small">
                {[isAdmin && i.reportedBy ? i.reportedBy.name : "", relative(i.updatedAt), i.commentCount ? `${i.commentCount} replies` : ""]
                  .filter(Boolean)
                  .join(" · ")}
              </div>
              <div className="small clamp">{i.body}</div>
            </div>
          </li>
        ))}
      </ul>
    </>
  );
}

export function IssuePage({ id, isAdmin }: { id: string; isAdmin: boolean }) {
  const [issue, setIssue] = useState<Issue | null>(null);
  const [reply, setReply] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  const load = useCallback(() => {
    api
      .get<Issue>(`/api/v1/issues/${id}`)
      .then(setIssue)
      .catch((e) => setError(message(e)));
  }, [id]);
  useEffect(load, [load]);
  useLiveEvent<{ id: string }>("issue", (e) => {
    if (e.id === id) load();
  });

  async function send(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      setIssue(await api.post<Issue>(`/api/v1/issues/${id}/comments`, { body: reply.trim() }));
      setReply("");
    } catch (err) {
      setError(message(err));
    } finally {
      setBusy(false);
    }
  }

  async function setResolved(resolved: boolean) {
    try {
      setIssue(await api.post<Issue>(`/api/v1/issues/${id}/${resolved ? "resolve" : "reopen"}`));
    } catch (err) {
      setError(message(err));
    }
  }

  async function remove() {
    if (!confirm("Remove this report and its replies?")) return;
    try {
      await api.del(`/api/v1/admin/issues/${id}`);
      navigate("/issues", true);
    } catch (err) {
      setError(message(err));
    }
  }

  if (!issue) return <Alert>{error || "Loading…"}</Alert>;
  return (
    <>
      <div className="muted">
        <Link to="/issues" className="crumb">
          Problems
        </Link>
      </div>
      <h1>
        <Link to={`/item/${issue.itemId}`}>{itemName(issue)}</Link>
      </h1>
      <div className="facts muted">
        {ISSUE_KINDS[issue.kind]} ·{" "}
        {issue.status === "resolved" ? <span className="badge ok-badge">Solved</span> : <span className="badge warn-badge">Open</span>}
      </div>
      <ol className="thread">
        <li>
          <div className="muted small">
            {issue.reportedBy?.name ?? "Someone"} · <span title={when(issue.createdAt)}>{relative(issue.createdAt)}</span>
          </div>
          <p>{issue.body}</p>
        </li>
        {(issue.comments ?? []).map((c) => (
          <li key={c.id}>
            <div className="muted small">
              {c.user?.name ?? "Someone"} · <span title={when(c.createdAt)}>{relative(c.createdAt)}</span>
            </div>
            <p>{c.body}</p>
          </li>
        ))}
      </ol>
      <form onSubmit={send}>
        <Field label="Reply">
          <textarea value={reply} onChange={(e) => setReply(e.target.value)} rows={3} maxLength={2000} required />
        </Field>
        <Alert>{error}</Alert>
        <div className="actions">
          <button className="primary" disabled={busy || !reply.trim()}>
            Send
          </button>
          {issue.status === "open" ? (
            <button type="button" onClick={() => void setResolved(true)}>
              Mark as solved
            </button>
          ) : (
            <button type="button" onClick={() => void setResolved(false)}>
              Open again
            </button>
          )}
          {isAdmin && (
            <button type="button" className="danger" onClick={() => void remove()}>
              Remove
            </button>
          )}
        </div>
      </form>
    </>
  );
}

/** Report a problem with the title on the item page. */
export function ReportIssueDialog({ item, onClose }: { item: ItemDetail; onClose: () => void }) {
  const [kind, setKind] = useState<Issue["kind"]>("video");
  const [body, setBody] = useState("");
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setBusy(true);
    setError("");
    try {
      const i = await api.post<Issue>(`/api/v1/items/${item.id}/issues`, { kind, body: body.trim() });
      navigate(`/issues/${i.id}`);
    } catch (err) {
      setError(message(err));
      setBusy(false);
    }
  }

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <form className="card modal" onClick={(e) => e.stopPropagation()} onSubmit={submit} aria-label="Report a problem">
        <h2>Report a problem with {item.title}</h2>
        <Field label="What is wrong">
          <select value={kind} onChange={(e) => setKind(e.target.value as Issue["kind"])}>
            {Object.entries(ISSUE_KINDS).map(([k, label]) => (
              <option key={k} value={k}>
                {label}
              </option>
            ))}
          </select>
        </Field>
        <Field label="Details" hint="Where in the title, on which device … The admins are told and can reply.">
          <textarea value={body} onChange={(e) => setBody(e.target.value)} rows={4} maxLength={2000} required />
        </Field>
        <Alert>{error}</Alert>
        <div className="actions">
          <button className="primary" disabled={busy || !body.trim()}>
            Report
          </button>
          <button type="button" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </div>
  );
}
