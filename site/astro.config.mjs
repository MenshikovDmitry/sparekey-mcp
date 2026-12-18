// @ts-check
import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import starlightLlmsTxt from 'starlight-llms-txt';

// GitHub Pages serves the site at /<repo>/. With a custom domain, set
// SITE to it and BASE to '/'.
const site = process.env.SITE ?? 'https://menshikovdmitry.github.io';
const base = process.env.BASE ?? '/sparekey-mcp';
const repo = 'https://github.com/MenshikovDmitry/sparekey-mcp';

export default defineConfig({
	site,
	base,
	trailingSlash: 'ignore',
	integrations: [
		starlight({
			title: 'sparekey',
			description:
				'Let AI agents call any HTTP API without ever seeing your tokens. A light, self-hosted MCP server: you approve the endpoints, sparekey holds the keys.',
			logo: { src: './src/assets/logo.svg' },
			favicon: '/favicon.svg',
			social: [{ icon: 'github', label: 'GitHub', href: repo }],
			editLink: { baseUrl: `${repo}/edit/main/site/` },
			lastUpdated: true,
			customCss: ['./src/styles/theme.css'],
			components: {
				PageTitle: './src/components/PageTitle.astro',
				ThemeProvider: './src/components/ThemeProvider.astro',
			},
			head: [
				{ tag: 'link', attrs: { rel: 'alternate', type: 'text/plain', href: `${base}/llms.txt`, title: 'llms.txt' } },
			],
			sidebar: [
				{ label: 'Get started', items: [{ slug: 'start/quick-start' }, { slug: 'agents/for-agents' }] },
				{
					label: 'Connect your agent',
					items: [{ slug: 'agents/claude' }, { slug: 'agents/claude-code' }, { slug: 'agents/other-clients' }],
				},
				{
					label: 'Services',
					items: [
						{ slug: 'services', label: 'All services' },
						{
							label: 'Tested',
							items: [
								{ slug: 'services/cloudflare' },
								{ slug: 'services/firefly-iii' },
								{ slug: 'services/gitea' },
								{ slug: 'services/manyfold' },
								{ slug: 'services/session-login-apps' },
							],
						},
						{
							label: 'Untested',
							collapsed: true,
							items: [
								{ slug: 'services/azure-devops' },
								{ slug: 'services/github-app' },
								{ slug: 'services/home-assistant' },
								{ slug: 'services/immich' },
								{ slug: 'services/synology-dsm' },
							],
						},
						{ slug: 'services/any-api' },
					],
				},
				{ label: 'Understand', items: [{ slug: 'concepts/how-it-works' }, { slug: 'concepts/approvals' }, { slug: 'concepts/access' }, { slug: 'concepts/security' }] },
			],
			plugins: [
				starlightLlmsTxt({
					projectName: 'sparekey',
					description:
						'Self-hosted MCP server that lets AI agents call HTTP APIs without seeing the API tokens. One MCP endpoint per instance; clients sign in with OAuth or send an agent key (`Authorization: Bearer kh_...`).',
					details: [
						'- Tools an agent gets: `list_services`, `search`, `http_get`, `http_write`, `suggest_paths`, `suggest_service`, `upload_url`, `check_approval`.',
						'- Rules are default deny and match method, path and optionally query parameters. Nothing an agent proposes is allowed until a person approves it in the admin UI.',
						'- An "ask" rule holds each matching call: the agent gets `approval_pending` with an id, calls `check_approval`, and resends the identical call once approved.',
						'- Each service recipe states the sparekey and app versions it was tested with, or says it is untested.',
					].join('\n'),
					optionalLinks: [
						{ label: 'README', url: `${repo}/blob/main/README.md`, description: 'Install, configuration and security reference' },
						{ label: 'Changelog', url: `${repo}/blob/main/CHANGELOG.md` },
					],
					customSets: [{ label: 'Service recipes', paths: ['services/**'], description: 'One page per app: auth, suggested rules, gotchas' }],
				}),
			],
		}),
	],
});
