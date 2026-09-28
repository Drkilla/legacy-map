<?php

namespace App\Command;

use App\Catalog\PriceCalculator;
use Symfony\Component\Console\Attribute\AsCommand;
use Symfony\Component\Console\Command\Command;
use Symfony\Component\Console\Input\InputArgument;
use Symfony\Component\Console\Input\InputInterface;
use Symfony\Component\Console\Output\OutputInterface;

#[AsCommand(name: 'app:catalog:sum')]
final class CatalogSumCommand extends Command
{
    public function __construct(private PriceCalculator $calculator)
    {
        parent::__construct();
    }

    protected function configure(): void
    {
        $this->addArgument('lines', InputArgument::REQUIRED);
    }

    protected function execute(InputInterface $input, OutputInterface $output): int
    {
        $lines = (int) $input->getArgument('lines');
        $output->writeln(sprintf('lines=%d sum=%d', $lines, $this->calculator->sumPrices($lines)));

        return Command::SUCCESS;
    }
}
