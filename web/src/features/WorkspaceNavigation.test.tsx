import { fireEvent, render, screen, within } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { SettingsNavigation, WorkspaceDock } from './WorkspaceNavigation';

it('gives Leader an independent Dock destination without settings navigation', () => {
  const navigate = vi.fn();
  render(<><SettingsNavigation page="planning" navigate={navigate} /><WorkspaceDock page="planning" navigate={navigate} /></>);
  const dock = within(screen.getByRole('navigation', { name: '工作台页面' }));
  expect(dock.getByRole('button', { name: 'Leader 活动' }).getAttribute('aria-current')).toBe('page');
  expect(dock.getByRole('button', { name: '设置' }).getAttribute('aria-current')).toBeNull();
  expect(screen.queryByRole('navigation', { name: '管理与设置' })).toBeNull();
  expect(screen.queryByRole('button', { name: '返回设置' })).toBeNull();
  fireEvent.click(dock.getByRole('button', { name: 'Leader 活动' }));
  expect(navigate).toHaveBeenCalledWith('planning');
});

it('locates pairing and model administration in their existing pages and marks the active category', () => {
  render(<SettingsNavigation page="settings" section="backup" hasProject navigate={vi.fn()} />);
  const menu = within(screen.getByRole('navigation', { name: '设置分类' }));
  expect(menu.getByRole('link', { name: '备份与导出' }).getAttribute('aria-current')).toBe('page');
  expect(menu.getByRole('link', { name: 'Runner 配对与接入' }).getAttribute('href')).toBe('#connection');
  expect(menu.getByRole('link', { name: /工具与模型/ }).getAttribute('href')).toBe('#agents');
  expect(menu.getByRole('link', { name: '项目准备' }).getAttribute('href')).toBe('#initialization');
  expect(menu.queryByRole('link', { name: /Leader/ })).toBeNull();
});
