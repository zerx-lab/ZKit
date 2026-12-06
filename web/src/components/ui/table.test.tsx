import { render, screen, within } from "@testing-library/react";
import { expect, it } from "vitest";

import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from "./table";

it("exposes a table's caption, column headings and data together to assistive technology", () => {
  render(
    <Table>
      <TableCaption>Sessions</TableCaption>
      <TableHeader>
        <TableRow><TableHead>Device</TableHead><TableHead>Last seen</TableHead></TableRow>
      </TableHeader>
      <TableBody>
        <TableRow><TableCell>Phone</TableCell><TableCell>12:30</TableCell></TableRow>
      </TableBody>
    </Table>,
  );

  const sessions = within(screen.getByRole("table", { name: "Sessions" }));
  expect(sessions.getByRole("columnheader", { name: "Last seen" })).toHaveAttribute("scope", "col");
  expect(sessions.getByRole("row", { name: "Phone 12:30" })).toBeVisible();
});
