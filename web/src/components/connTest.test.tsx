import { render, screen } from "@testing-library/preact";

import type { ConnReport } from "../lib/types";
import { ConnTestResult } from "./connTest";

describe("ConnTestResult", () => {
  it("shows each step with its hint and the certificate chain", () => {
    const report: ConnReport = {
      destination: "prod",
      ok: false,
      steps: [
        { name: "tcp", target: "c:4317", status: "ok", ms: 1.25, detail: "connected" },
        {
          name: "tls",
          target: "c:4317",
          status: "fail",
          ms: 3,
          detail: "x509: certificate signed by unknown authority",
          hint: "Set tls.ca_file",
          tls: {
            version: "",
            cipher: "",
            server_name: "c",
            client_cert_requested: true,
            client_cert_sent: false,
            chain: [
              {
                subject: "CN=c",
                issuer: "CN=ca",
                not_before: "2026-01-01T00:00:00Z",
                not_after: "2027-01-01T00:00:00Z",
              },
            ],
          },
        },
      ],
    };
    render(<ConnTestResult report={report} />);
    expect(screen.getByText("failed")).toBeTruthy();
    expect(screen.getByText("TCP connect")).toBeTruthy();
    expect(screen.getByText("1.3 ms")).toBeTruthy();
    expect(screen.getByText("Set tls.ca_file")).toBeTruthy();
    expect(screen.getByText("CN=c")).toBeTruthy();
    expect(screen.getByText(/requested, none sent/)).toBeTruthy();
  });
});
