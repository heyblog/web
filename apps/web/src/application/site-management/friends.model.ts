import type { FriendLinks } from '../../api/site-management/site-management.types.ts';

export function friendWorkspace(links: FriendLinks, readOnly: boolean) {
  return {
    editable: links.can_edit && !readOnly,
    active: links.items.filter((link) => link.link_status === 'ACTIVE'),
    withdrawable: links.pending.filter(
      (request) => request.status === 'PENDING' || request.status === 'DEFERRED',
    ),
  };
}
