export interface StalenessStats {
  days_unread?: number;
  human_read_count?: number;
  agent_read_count?: number;
}

const STALENESS_STALE_DAYS = 30;
const STALENESS_AGING_DAYS = 7;

/**
 * Shows read-state badges from catalog stats. Catalog reads do not append a
 * read event, so "bots only" and aging states remain visible before the reader
 * opens the article and changes those stats.
 */
export default function StalenessIndicator({
  article,
}: {
  article: StalenessStats;
}) {
  const daysUnread = article.days_unread ?? 0;
  const humanReadCount = article.human_read_count ?? 0;
  const agentReadCount = article.agent_read_count ?? 0;

  if (agentReadCount > 0 && humanReadCount === 0) {
    return (
      <span
        className="wk-staleness-badge wk-staleness-agents-only"
        role="status"
        aria-label="Article accessed by bots only — never opened by a human"
      >
        bots only
      </span>
    );
  }
  if (daysUnread >= STALENESS_STALE_DAYS) {
    return (
      <span
        className="wk-staleness-badge wk-staleness-stale"
        role="status"
        aria-label={`Article not read in ${daysUnread} days`}
      >
        unread 30d+
      </span>
    );
  }
  if (daysUnread >= STALENESS_AGING_DAYS) {
    return (
      <span
        className="wk-staleness-badge wk-staleness-aging"
        role="status"
        aria-label={`Article not read in ${daysUnread} days`}
      >
        unread 7d+
      </span>
    );
  }
  return null;
}
