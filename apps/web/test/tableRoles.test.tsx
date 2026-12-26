import { render, screen } from '@testing-library/react';
import { expect, it } from 'vite-plus/test';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';

const names = (role: string) => screen.getAllByRole(role).map((e) => e.textContent);

// The roles are written out (see components/ui/table.tsx), so they must not hide what `scope` says.
it('names a heading by what it heads', () => {
  render(
    <Table>
      <TableHeader>
        <TableRow>
          <TableHead>Now</TableHead>
          <TableHead scope="col">After</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        <TableRow>
          <TableHead scope="row">Visible to</TableHead>
          <TableCell>Everyone</TableCell>
        </TableRow>
      </TableBody>
    </Table>,
  );
  expect(names('columnheader')).toEqual(['Now', 'After']);
  expect(names('rowheader')).toEqual(['Visible to']);
});
