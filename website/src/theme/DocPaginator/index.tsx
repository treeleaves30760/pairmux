import React, {type ReactNode} from 'react';
import {useDocsSidebar} from '@docusaurus/plugin-content-docs/client';
import DocPaginator from '@theme-original/DocPaginator';
import type {Props} from '@theme/DocPaginator';

// Pagination titles are generated before sidebar translations are applied.
// Reuse the translated labels on links to the English-only top-level docs.
export default function DocPaginatorWrapper(props: Props): ReactNode {
  const sidebar = useDocsSidebar();
  function localized(link: Props['next']) {
    if (!link) return link;
    const item = sidebar?.items.find(
      (entry) => entry.type === 'link' && entry.href === link.permalink,
    );
    return item?.type === 'link' ? {...link, title: item.label} : link;
  }

  return (
    <DocPaginator
      {...props}
      previous={localized(props.previous)}
      next={localized(props.next)}
    />
  );
}
