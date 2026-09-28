<?php

namespace App\Controller;

use App\Catalog\PriceCalculator;
use Symfony\Component\HttpFoundation\JsonResponse;
use Symfony\Component\HttpFoundation\Request;
use Symfony\Component\Routing\Attribute\Route;

final class CatalogController
{
    public function __construct(private PriceCalculator $calculator)
    {
    }

    #[Route('/catalog/prices', name: 'catalog_prices', methods: ['GET'])]
    public function prices(Request $request): JsonResponse
    {
        $lines = max(1, min(2000000, $request->query->getInt('lines', 10)));

        return new JsonResponse(['lines' => $lines, 'sum' => $this->calculator->sumPrices($lines)]);
    }
}
