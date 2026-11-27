import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";

import { TaskArtifactsView } from "./TaskArtifactsView";

describe("TaskArtifactsView", () => {
  it("renders every published wiki file and marks the primary", () => {
    render(
      <TaskArtifactsView
        artifact="team/reviews/internal.md"
        artifacts={["team/reviews/internal.md", "team/reviews/public.md"]}
      />,
    );

    expect(screen.getByTestId("task-artifacts")).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "team/reviews/internal.md" }),
    ).toHaveAttribute("href", "#/wiki/team/reviews/internal.md");
    expect(
      screen.getByRole("link", { name: "team/reviews/public.md" }),
    ).toHaveAttribute("href", "#/wiki/team/reviews/public.md");
    expect(screen.getAllByText("Primary")).toHaveLength(1);
    expect(screen.getAllByText("Primary")[0].previousSibling?.textContent).toBe(
      "team/reviews/internal.md",
    );
  });

  it("falls back to the legacy singular artifact", () => {
    render(<TaskArtifactsView artifact="team/emails/legacy.md" />);
    expect(
      screen.getByRole("link", { name: "team/emails/legacy.md" }),
    ).toBeInTheDocument();
    expect(screen.getByText("Primary")).toBeInTheDocument();
  });

  it("deduplicates paths and keeps non-wiki artifact ids readable", () => {
    render(
      <TaskArtifactsView
        artifacts={[
          "team/reviews/one.md",
          "team/reviews/one.md",
          "ra_0123456789abcdef",
        ]}
      />,
    );
    expect(screen.getAllByRole("link")).toHaveLength(1);
    expect(screen.getByText("ra_0123456789abcdef").tagName).toBe("CODE");
  });

  it("renders nothing when the task has no delivered files", () => {
    const { container } = render(<TaskArtifactsView />);
    expect(container).toBeEmptyDOMElement();
  });
});
