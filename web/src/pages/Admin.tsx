import { useCallback, useEffect, useState } from "react";
import { api, type BackupFile, type Job, type ScheduledTask } from "../api";
import { Alert } from "../components";
import { useLiveEvent } from "../events";
import { backupKind, bytes, interval, jobState, kindName, relative, when } from "../format";
import { t } from "../i18n";

const message = (e: unknown) => (e instanceof Error ? e.message : String(e));


const JOB_LIMIT = 15;

export function Jobs() {
  const [jobs, setJobs] = useState<Job[] | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(() => {
    api
      .get<Job[]>(`/api/v1/admin/jobs?limit=${JOB_LIMIT}`)
      .then(setJobs)
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(load, [load]);
  useLiveEvent("resync", load);
  useLiveEvent<Job>("job.updated", (j) =>
    setJobs((cur) => {
      if (!cur) return cur;
      const i = cur.findIndex((x) => x.id === j.id);
      if (i === -1) return [j, ...cur].slice(0, JOB_LIMIT);
      const next = cur.slice();
      next[i] = j;
      return next;
    }),
  );

  async function cancel(j: Job) {
    try {
      await api.post(`/api/v1/admin/jobs/${encodeURIComponent(j.id)}/cancel`);
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <section className="panel">
      <h2>
        {t("Background tasks")} <span className="live" title={t("Updates live")} />
      </h2>
      <Alert>{error}</Alert>
      {jobs === null ? (
        <p className="muted">{t("Loading…")}</p>
      ) : jobs.length === 0 ? (
        <p className="muted">{t("No tasks have run yet.")}</p>
      ) : (
        <ul className="list">
          {jobs.map((j) => (
            <li key={j.id}>
              <div className="grow">
                <strong>{kindName(j.kind)}</strong>
                <span className={`state state-${j.state}`}>{jobState(j.state)}</span>
                {j.state === "running" && (
                  <div className="progress" aria-label={`${Math.round(j.progress * 100)}%`}>
                    <div style={{ width: `${Math.max(4, j.progress * 100)}%` }} />
                  </div>
                )}
                <div className="muted small">
                  {j.finishedAt ? t("finished {when}", { when: relative(j.finishedAt) }) : t("queued {when}", { when: relative(j.createdAt) })}
                  {j.attempts > 1 && ` · ${t("attempt {n} of {max}", { n: j.attempts, max: j.maxAttempts })}`}
                </div>
                {j.lastError && j.state !== "succeeded" && <div className="error small">{j.lastError}</div>}
              </div>
              {(j.state === "queued" || j.state === "running") && (
                <button className="small" onClick={() => void cancel(j)}>
                  {t("Cancel")}
                </button>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

export function Backups({ isOwner }: { isOwner: boolean }) {
  const [files, setFiles] = useState<BackupFile[] | null>(null);
  const [error, setError] = useState("");
  const [pending, setPending] = useState<string | null>(null);

  const load = useCallback(() => {
    api
      .get<BackupFile[]>("/api/v1/admin/backups")
      .then(setFiles)
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(load, [load]);
  useLiveEvent("resync", load);
  useLiveEvent<Job>("job.updated", (j) => {
    if (j.kind !== "backup") return;
    if (j.state === "succeeded") load();
    if (j.id === pending && (j.state === "succeeded" || j.state === "failed" || j.state === "cancelled")) {
      setPending(null);
      if (j.state === "failed") setError(j.lastError ?? t("Backup failed"));
    }
  });

  async function backupNow() {
    setError("");
    try {
      const j = await api.post<Job>("/api/v1/admin/backups");
      setPending(j.id);
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <section className="panel">
      <div className="panel-head">
        <h2>{t("Backups")}</h2>
        <button className="small primary" onClick={() => void backupNow()} disabled={pending !== null}>
          {pending ? t("Backing up…") : t("Back up now")}
        </button>
      </div>
      <p className="muted small">
        {t("Backups work with either database: restore one with")} <code>muncher restore</code>.
      </p>
      <Alert>{error}</Alert>
      {files === null ? (
        <p className="muted">{t("Loading…")}</p>
      ) : files.length === 0 ? (
        <p className="muted">{t("No backups yet.")}</p>
      ) : (
        <ul className="list">
          {files.slice(0, 8).map((f) => (
            <li key={f.name}>
              <div>
                <strong>{when(f.createdAt)}</strong>
                <span className="badge muted-badge">{backupKind(f.kind)}</span>
                <div className="muted small">{bytes(f.size)}</div>
              </div>
              {isOwner && (
                <a className="button small" href={`/api/v1/admin/backups/${encodeURIComponent(f.name)}`} download>
                  {t("Download")}
                </a>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

export function Tasks() {
  const [tasks, setTasks] = useState<ScheduledTask[] | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(() => {
    api
      .get<ScheduledTask[]>("/api/v1/admin/tasks")
      .then(setTasks)
      .catch((e) => setError(message(e)));
  }, []);
  useEffect(load, [load]);
  useLiveEvent("resync", load);

  async function toggle(task: ScheduledTask) {
    try {
      const updated = await api.patch<ScheduledTask>(`/api/v1/admin/tasks/${encodeURIComponent(task.key)}`, {
        enabled: !task.enabled,
      });
      setTasks((cur) => cur?.map((x) => (x.key === task.key ? updated : x)) ?? null);
    } catch (e) {
      setError(message(e));
    }
  }

  async function runNow(task: ScheduledTask) {
    try {
      await api.post(`/api/v1/admin/tasks/${encodeURIComponent(task.key)}/run`);
      load();
    } catch (e) {
      setError(message(e));
    }
  }

  return (
    <section className="panel">
      <h2>{t("Scheduled tasks")}</h2>
      <Alert>{error}</Alert>
      {tasks === null ? (
        <p className="muted">{t("Loading…")}</p>
      ) : (
        <ul className="list">
          {tasks.map((task) => (
            <li key={task.key}>
              <div className="grow">
                <strong>{kindName(task.kind)}</strong>
                <div className="muted small">{task.description}</div>
                <div className="muted small">
                  {task.enabled ? `${interval(task.intervalMinutes)} · ${t("next {when}", { when: relative(task.nextRunAt) })}` : t("paused")}
                </div>
              </div>
              <label className="switch" title={task.enabled ? t("Pause") : t("Resume")}>
                <input type="checkbox" checked={task.enabled} onChange={() => void toggle(task)} />
                <span aria-hidden />
                <span className="sr-only">{task.enabled ? t("Enabled") : t("Paused")}</span>
              </label>
              <button className="small" onClick={() => void runNow(task)}>
                {t("Run now")}
              </button>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
