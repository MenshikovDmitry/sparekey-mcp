// A plain Markdown copy of every page at <page>.md, for agents.
import type { APIRoute, GetStaticPaths } from 'astro';
import { getCollection } from 'astro:content';

export const getStaticPaths = (async () => {
	const docs = await getCollection('docs');
	return docs.map((entry) => ({ params: { slug: entry.id }, props: { entry } }));
}) satisfies GetStaticPaths;

export const GET: APIRoute = ({ props }) => {
	const { entry } = props as { entry: Awaited<ReturnType<typeof getCollection<'docs'>>>[number] };
	const d = entry.data;
	const meta = [
		d.description && `> ${d.description}`,
		d.service && `Service: ${d.service}. Status: ${d.status ?? 'untested'}.${d.tested ? ` Tested with: ${d.tested}.` : ''}`,
		d.auth && `Auth: ${d.auth}`,
		d.spec && `API spec: ${d.spec}`,
	].filter(Boolean);
	const text = `# ${d.title}\n\n${meta.length ? meta.join('\n\n') + '\n\n' : ''}${entry.body ?? ''}\n`;
	return new Response(text, { headers: { 'Content-Type': 'text/markdown; charset=utf-8' } });
};
