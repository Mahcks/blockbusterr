// @ts-check
import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import { unified } from '@astrojs/markdown-remark';

const base = process.env.DOCS_BASE || '/';
const isVersioned = base !== '/';
const basePath = base.replace(/\/$/, '');

function prefixVersionedLinks() {
	return (tree) => {
		const walk = (node) => {
			if (node.type === 'link' && node.url?.startsWith('/') && !node.url.startsWith('//')) {
				node.url = `${basePath}${node.url}`;
			}
			node.children?.forEach(walk);
		};
		walk(tree);
	};
}

// https://astro.build/config
export default defineConfig({
	site: 'https://blockbusterr.dev',
	base,
	redirects: {
		'/concepts/filters': `${base}concepts/rules/`,
	},
	markdown: { processor: unified({ remarkPlugins: [prefixVersionedLinks] }) },
	integrations: [
		starlight({
			title: isVersioned ? 'Blockbusterr v2' : 'Blockbusterr',
			description: 'Find movies and shows, apply your preferences, and control what gets added to your library',
			tagline: 'Smart content discovery for your media server',
			components: {
				SiteTitle: './src/components/VersionedSiteTitle.astro',
			},
			
			// Logo (optional - add logo file to public/)
			// logo: {
			// 	src: './src/assets/logo.svg',
			// 	alt: 'Blockbusterr Logo',
			// },
			
			// Favicon (optional)
			favicon: '/favicon.svg',
			
			// Head tags for SEO
			head: [
				{
					tag: 'meta',
					attrs: {
						property: 'og:image',
						content: 'https://blockbusterr.dev/banner.png',
					},
				},
				{
					tag: 'script',
					attrs: {
						defer: true,
						src: 'https://static.cloudflareinsights.com/beacon.min.js',
						'data-cf-beacon': '{"token": "d3a46d82612243b18b3bc3e640f37803"}',
					},
				},
			],
			
			social: [
				{
					icon: 'github',
					label: 'GitHub',
					href: 'https://github.com/mahcks/blockbusterr',
				},
				{
					icon: 'discord',
					label: 'Discord',
					href: 'https://discord.com/invite/c8vb3VZqmg',
				}
			],
			
			// Edit link (optional - links to GitHub)
			editLink: {
				baseUrl: 'https://github.com/mahcks/blockbusterr/edit/main/docs/',
			},
			
			// Last updated timestamp
			lastUpdated: true,
			
			// Pagination (prev/next at bottom)
			pagination: true,
			
			sidebar: [
				{
					label: 'Getting Started',
					items: [
						{ label: 'Introduction', slug: 'index' },
						{ label: 'Your first movie job', slug: 'getting-started/quickstart' },
						{ label: 'Installation', slug: 'getting-started/installation' },
						{ label: 'Deployment platforms', slug: 'getting-started/deployment-platforms' },
						{ label: 'Configuration', slug: 'getting-started/configuration' },
						{ label: 'Upgrading to v2', slug: 'getting-started/upgrading-to-v2' },
					],
				},
				{
					label: 'Using Blockbusterr',
					items: [
						{ label: 'Jobs Overview', slug: 'concepts/jobs' },
						{ label: 'Rules', slug: 'concepts/rules' },
						{ label: 'Smart Jobs', slug: 'concepts/smart-jobs' },
						{ label: 'Integration Modes', slug: 'concepts/integration-modes' },
						{ label: 'Activity & Troubleshooting', slug: 'concepts/activity' },
					],
				},
				{
					label: 'Examples',
					items: [
						{ label: 'Use Cases & Examples', slug: 'examples/use-cases' },
					],
				},
				{
					label: 'Integrations',
					items: [
						{ label: 'Radarr', slug: 'integrations/radarr' },
						{ label: 'Sonarr', slug: 'integrations/sonarr' },
						{ label: 'Jellyseerr/Seerr', slug: 'integrations/jellyseerr' },
						{ label: 'TMDB (Optional)', slug: 'integrations/tmdb' },
						{ label: 'Simkl (Optional)', slug: 'integrations/simkl' },
						{ label: 'Steven Lu (Optional)', slug: 'integrations/stevenlu' },
						{ label: 'MDBList (Optional)', slug: 'integrations/mdblist' },
						{ label: 'Trakt (Optional)', slug: 'integrations/trakt' },
						{ label: 'Letterboxd (Experimental)', slug: 'integrations/letterboxd' },
					],
				},
				{
					label: 'API Reference',
					items: [
						{ label: 'Overview', slug: 'api/overview' },
						{ label: 'Jobs API', slug: 'api/jobs' },
						{ label: 'Rules API', slug: 'api/rules' },
						{ label: 'Activity API', slug: 'api/activity' },
						{ label: 'Configuration API', slug: 'api/config' },
					],
				},
			],
			customCss: ['./src/styles/custom.css'],
		}),
	],
});
