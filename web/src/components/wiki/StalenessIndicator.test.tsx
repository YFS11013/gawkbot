import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import StalenessIndicator from "./StalenessIndicator";

describe("<StalenessIndicator>", () => {
  it("prioritizes bots-only over aging and uses the styled agents-only class", () => {
    render(
      <StalenessIndicator
        article={{ agent_read_count: 3, human_read_count: 0, days_unread: 45 }}
      />,
    );
    const badge = screen.getByRole("status", {
      name: "Article accessed by bots only — never opened by a human",
    });
    expect(badge).toHaveTextContent("bots only");
    expect(badge).toHaveClass("wk-staleness-agents-only");
    expect(screen.queryByText("unread 30d+")).not.toBeInTheDocument();
  });

  it.each([30, 31, 45])("shows unread 30d+ at %i days", (days) => {
    render(
      <StalenessIndicator
        article={{
          agent_read_count: 0,
          human_read_count: 2,
          days_unread: days,
        }}
      />,
    );
    expect(screen.getByText("unread 30d+")).toBeInTheDocument();
    expect(screen.queryByText("unread 7d+")).not.toBeInTheDocument();
  });

  it.each([7, 14, 29])("shows unread 7d+ at %i days", (days) => {
    render(
      <StalenessIndicator
        article={{
          agent_read_count: 0,
          human_read_count: 1,
          days_unread: days,
        }}
      />,
    );
    expect(screen.getByText("unread 7d+")).toBeInTheDocument();
    expect(screen.queryByText("unread 30d+")).not.toBeInTheDocument();
  });

  it("shows nothing for a recently-read article", () => {
    render(
      <StalenessIndicator
        article={{ agent_read_count: 1, human_read_count: 2, days_unread: 3 }}
      />,
    );
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
  });
});
