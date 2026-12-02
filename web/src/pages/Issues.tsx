import { useCallback, useEffect, useState, type FormEvent } from "react";
import { api, type Issue, type ItemDetail } from "../api";
import { Alert, Backdrop, Field, Needs, needs, ask } from "../components";
import { useLiveEvent } from "../events";
import { count, relative, when } from "../format";
import { N_, t } from "../i18n";
import { Link, navigate } from "../router";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));

export const ISSUE_KINDS: Record<Issue["kind"], string> = {
  video: N_("Picture"),
  audio: N_("Sound"),
  subtitle: N_("Subtitles"),
  metadata: N_("Wrong details or artwork"),
  other: N_("Something else"),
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
      <h1>{isAdmin ? t("Reported problems") : t("Problems you reported")}</h1>
      <nav className="tabs" aria-label={t("Filter")}>
        {[
          ["open", t("Open")],
          ["resolved", t("Solved")],
          ["", t("All")],
        ].map(([s, label]) => (
          <Link key={s || "all"} to={`/issues?status=${s}`} className={status === s ? "tab active" : "tab"}>
            {label}
          </Link>
        ))}
      </nav>
      <Alert>{error}</Alert>
      {list && list.length === 0 && (
        <p className="muted">{t("Nothing here. Problems with a title are reported from its page (\"Report a problem\").")}</p>
      )}
      <ul className="list">
        {(list ?? []).map((i) => (
          <li key={i.id}>
            <div className="grow">
              <Link to={`/issues/${i.id}`}>
                <strong>{itemName(i)}</strong>
              </Link>{" "}
              <span className="badge muted-badge">{t(ISSUE_KINDS[i.kind])}</span>{" "}
              {i.status === "resolved" ? <span className="badge ok-badge">{t("Solved")}</span> : <span className="badge warn-badge">{t("Open")}</span>}
              <div className="muted small">
                {[isAdmin && i.reportedBy ? i.reportedBy.name : "", relative(i.updatedAt), i.commentCount ? count(i.commentCount, "reply", "replies") : ""]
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
    if (!(await ask(t("Remove this report and its replies?")))) return;
    try {
      await api.del(`/api/v1/admin/issues/${id}`);
      navigate("/issues", true);
    } catch (err) {
      setError(message(err));
    }
  }

  if (!issue) return <Alert>{error || t("Loading…")}</Alert>;
  return (
    <>
      <div className="muted">
        <Link to="/issues" className="crumb">
          {t("Problems")}
        </Link>
      </div>
      <h1>
        <Link to={`/item/${issue.itemId}`}>{itemName(issue)}</Link>
      </h1>
      <div className="facts muted">
        {t(ISSUE_KINDS[issue.kind])} ·{" "}
        {issue.status === "resolved" ? <span className="badge ok-badge">{t("Solved")}</span> : <span className="badge warn-badge">{t("Open")}</span>}
      </div>
      <ol className="thread">
        <li>
          <div className="muted small">
            {issue.reportedBy?.name ?? t("Someone")} · <span title={when(issue.createdAt)}>{relative(issue.createdAt)}</span>
          </div>
          <p>{issue.body}</p>
        </li>
        {(issue.comments ?? []).map((c) => (
          <li key={c.id}>
            <div className="muted small">
              {c.user?.name ?? t("Someone")} · <span title={when(c.createdAt)}>{relative(c.createdAt)}</span>
            </div>
            <p>{c.body}</p>
          </li>
        ))}
      </ol>
      <form onSubmit={send}>
        <Field label={t("Reply")}>
          <textarea value={reply} onChange={(e) => setReply(e.target.value)} rows={3} maxLength={2000} required />
        </Field>
        <Alert>{error}</Alert>
        <Needs list={needs(!reply.trim() && t("Write a reply."))} />
        <div className="actions">
          <button className="primary" disabled={busy || !reply.trim()}>
            {t("Send")}
          </button>
          {issue.status === "open" ? (
            <button type="button" onClick={() => void setResolved(true)}>
              {t("Mark as solved")}
            </button>
          ) : (
            <button type="button" onClick={() => void setResolved(false)}>
              {t("Open again")}
            </button>
          )}
          {isAdmin && (
            <button type="button" className="danger" onClick={() => void remove()}>
              {t("Remove")}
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
    <Backdrop onClose={onClose}>
      <form className="card modal" onClick={(e) => e.stopPropagation()} onSubmit={submit} aria-label={t("Report a problem")}>
        <h2>{t("Report a problem with {title}", { title: item.title })}</h2>
        <Field label={t("What is wrong")}>
          <select value={kind} onChange={(e) => setKind(e.target.value as Issue["kind"])}>
            {Object.entries(ISSUE_KINDS).map(([k, label]) => (
              <option key={k} value={k}>
                {t(label)}
              </option>
            ))}
          </select>
        </Field>
        <Field label={t("Details")} hint={t("Where in the title, on which device … The admins are told and can reply.")}>
          <textarea value={body} onChange={(e) => setBody(e.target.value)} rows={4} maxLength={2000} required />
        </Field>
        <Alert>{error}</Alert>
        <Needs list={needs(!body.trim() && t("Describe the problem."))} />
        <div className="actions">
          <button className="primary" disabled={busy || !body.trim()}>
            {t("Report")}
          </button>
          <button type="button" onClick={onClose}>
            {t("Cancel")}
          </button>
        </div>
      </form>
    </Backdrop>
  );
}
