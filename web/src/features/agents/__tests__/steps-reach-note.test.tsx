import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { StepsReachNote } from "@/features/agents/steps-reach-note";

describe("what a step keeps open behind the run (NT-023)", () => {
  it("tells the author that reads stay and writes close", () => {
    render(<StepsReachNote />);

    expect(
      screen.getByText(/leituras de um passo seguem disponíveis/i),
    ).toBeInTheDocument();
    expect(screen.getByText(/escritas, só até a execução passar/i)).toBeInTheDocument();
  });
});
