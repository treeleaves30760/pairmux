import type {SidebarsConfig} from '@docusaurus/plugin-content-docs';

// This runs in Node.js - Don't use client-side code here (browser APIs, JSX...)

const sidebars: SidebarsConfig = {
  docsSidebar: [
    'getting-started',
    {type: 'doc', id: 'cli-reference', label: 'CLI Reference'},
    'concepts',
    'security',
    'compatibility',
    'skills',
    'integrations',
    {
      type: 'category',
      label: 'Guides',
      collapsed: false,
      items: [
        'guides/administration',
        'guides/long-running-commands',
        'guides/interactive-programs',
        'guides/human-collaboration',
        'guides/approval-policy',
        'guides/multi-agent-sharing',
        'guides/agent-hierarchy',
        'guides/kohakuterrarium',
        'guides/fleet-recovery',
        'guides/subagent-tree',
        'guides/tui',
        'guides/export-replay',
      ],
    },
    {type: 'doc', id: 'changelog', label: 'Changelog'},
  ],
};

export default sidebars;
