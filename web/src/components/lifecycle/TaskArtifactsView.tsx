interface TaskArtifactsViewProps {
  /** Legacy primary artifact reference. */
  artifact?: string;
  /** Complete published-artifact list from the broker. */
  artifacts?: string[];
}

function isWikiPath(path: string): boolean {
  return path.startsWith("team/") && !path.startsWith("ra_");
}

/**
 * TaskArtifactsView — the human-readable delivery list in the task detail
 * rail. The broker keeps every published wiki path in `artifacts[]`; older
 * tasks only have `artifact`, so the list falls back to that single value.
 */
export function TaskArtifactsView({
  artifact,
  artifacts,
}: TaskArtifactsViewProps) {
  const paths = [...(artifacts ?? []), ...(artifact ? [artifact] : [])]
    .map((path) => path.trim())
    .filter(Boolean);
  const unique = [...new Set(paths)];
  if (unique.length === 0) return null;
  const primary = artifact?.trim() || unique[0];

  return (
    <div className="task-artifacts" data-testid="task-artifacts">
      <span className="task-artifacts-label">Delivered files</span>
      <ul className="task-artifacts-list">
        {unique.map((path) => (
          <li className="task-artifacts-item" key={path}>
            {isWikiPath(path) ? (
              <a
                className="task-artifacts-link task-artifacts-link--wiki"
                href={`#/wiki/${encodeURI(path)}`}
              >
                {path}
              </a>
            ) : (
              <code className="task-artifacts-link">{path}</code>
            )}
            {path === primary ? (
              <span className="task-artifacts-primary">Primary</span>
            ) : null}
          </li>
        ))}
      </ul>
    </div>
  );
}
