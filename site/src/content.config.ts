import { defineCollection } from 'astro:content';
import { z } from 'astro/zod';
import { docsLoader } from '@astrojs/starlight/loaders';
import { docsSchema } from '@astrojs/starlight/schema';

// Service recipes carry what they were tested with, so a reader can tell a
// recipe from a real run apart from one written from the app's docs.
export const collections = {
	docs: defineCollection({
		loader: docsLoader(),
		schema: docsSchema({
			extend: z.object({
				service: z.string().optional(),
				auth: z.string().optional(),
				spec: z.string().optional(),
				tested: z.string().optional(),
				status: z.enum(['tested', 'community', 'untested']).optional(),
				// Ids from src/data/logos.ts, shown on the Services cards.
				logos: z.array(z.string()).optional(),
			}),
		}),
	}),
};
